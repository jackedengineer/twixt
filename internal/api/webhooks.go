package api

import (
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/jackedengineer/twixt/internal/event"
	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/store"
	"github.com/jackedengineer/twixt/internal/webhook"
)

type webhooks struct {
	svc *webhook.Service
	log *slog.Logger
}

type endpointJSON struct {
	ID             string   `json:"id"`
	Object         string   `json:"object"`
	Mode           string   `json:"mode"`
	URL            string   `json:"url"`
	Events         []string `json:"events"`
	Description    string   `json:"description"`
	Status         string   `json:"status"`
	DisabledReason *string  `json:"disabled_reason"`
	// Secret is returned only by the request that creates the endpoint.
	Secret    string    `json:"secret,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type deliveryJSON struct {
	ID                 string     `json:"id"`
	Object             string     `json:"object"`
	EndpointID         string     `json:"endpoint_id"`
	Status             string     `json:"status"`
	Attempts           int32      `json:"attempts"`
	LastResponseStatus *int32     `json:"last_response_status"`
	LastError          *string    `json:"last_error"`
	NextAttemptAt      *time.Time `json:"next_attempt_at"`
	CompletedAt        *time.Time `json:"completed_at"`
	CreatedAt          time.Time  `json:"created_at"`
}

// eventJSON is the webhook payload plus what became of its deliveries.
type eventJSON struct {
	webhook.Payload
	Deliveries []deliveryJSON `json:"deliveries"`
}

func endpointToJSON(e store.WebhookEndpoint, withSecret bool) endpointJSON {
	out := endpointJSON{
		ID: e.ID, Object: "webhook_endpoint", Mode: e.Mode, URL: e.Url, Events: e.Events, Description: e.Description,
		Status: e.Status, DisabledReason: e.DisabledReason, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
	if withSecret {
		out.Secret = e.Secret
	}
	return out
}

func eventToJSON(e webhook.Event) eventJSON {
	out := eventJSON{Payload: webhook.PayloadOf(e.Event), Deliveries: make([]deliveryJSON, len(e.Deliveries))}
	for i, d := range e.Deliveries {
		j := deliveryJSON{
			ID: d.ID, Object: "webhook_delivery", EndpointID: d.EndpointID, Status: d.Status, Attempts: d.Attempts,
			LastResponseStatus: d.LastResponseStatus, LastError: d.LastError, CompletedAt: d.CompletedAt, CreatedAt: d.CreatedAt,
		}
		if d.Status == "pending" {
			j.NextAttemptAt = &d.NextAttemptAt
		}
		out.Deliveries[i] = j
	}
	return out
}

func (h webhooks) createEndpoint(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL         string   `json:"url"`
		Events      []string `json:"events"`
		Description string   `json:"description"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	ep, err := h.svc.CreateEndpoint(r.Context(), scope(r), webhook.CreateParams{URL: body.URL, Events: body.Events, Description: body.Description})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, endpointToJSON(ep, true))
}

func (h webhooks) getEndpoint(w http.ResponseWriter, r *http.Request) {
	ep, err := h.svc.GetEndpoint(r.Context(), scope(r), chi.URLParam(r, "id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, endpointToJSON(ep, false))
}

func (h webhooks) listEndpoints(w http.ResponseWriter, r *http.Request) {
	rows, err := h.svc.ListEndpoints(r.Context(), scope(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	data := make([]endpointJSON, len(rows))
	for i, ep := range rows {
		data[i] = endpointToJSON(ep, false)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data, "has_more": false})
}

func (h webhooks) deleteEndpoint(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := h.svc.DeleteEndpoint(r.Context(), scope(r), id); err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": id, "object": "webhook_endpoint", "deleted": true})
}

func (h webhooks) getEvent(w http.ResponseWriter, r *http.Request) {
	e, err := h.svc.GetEvent(r.Context(), scope(r), chi.URLParam(r, "id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, eventToJSON(e))
}

func (h webhooks) listEvents(w http.ResponseWriter, r *http.Request) {
	limit, ok := pageLimit(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	p := webhook.ListEventsParams{Type: q.Get("type"), ObjectID: q.Get("object_id"), StartingAfter: q.Get("starting_after"), Limit: limit}
	if p.Type != "" && !slices.Contains(event.Types, p.Type) {
		httpx.WriteError(w, r, invalidParam("type", "type is not an event type.", "Use a type such as verification.verified or email.bounced. The API reference lists them all."))
		return
	}
	page, hasMore, err := h.svc.ListEvents(r.Context(), scope(r), p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	data := make([]eventJSON, len(page))
	for i, e := range page {
		data[i] = eventToJSON(e)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data, "has_more": hasMore})
}

func (h webhooks) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case writeCommonError(w, r, err):
	case errors.Is(err, webhook.ErrEndpointNotFound):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusNotFound, Type: httpx.TypeNotFound, Code: "webhook_endpoint_not_found", Param: "id",
			Message:    "No webhook endpoint with this id exists in this project and mode.",
			Suggestion: "List your endpoints with GET /v1/webhook_endpoints. Test and live mode have separate endpoints.",
		})
	case errors.Is(err, webhook.ErrEndpointLimit):
		// A conflict with what already exists, like the limits on domains
		// and API keys, not a fault in the request.
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusConflict, Type: httpx.TypeConflict, Code: "webhook_endpoint_limit_reached",
			Message:    "This project already has the maximum of 10 webhook endpoints in this mode.",
			Suggestion: "Delete an endpoint you no longer use with DELETE /v1/webhook_endpoints/{id}, or send several event types to one endpoint.",
		})
	case errors.Is(err, webhook.ErrEventNotFound):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusNotFound, Type: httpx.TypeNotFound, Code: "event_not_found", Param: "id",
			Message:    "No event with this id exists in this project and mode.",
			Suggestion: "Check the id, and that you are using a key for the same project and mode.",
		})
	default:
		writeInternalError(w, r, h.log, "webhook request failed", err)
	}
}
