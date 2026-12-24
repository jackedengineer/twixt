package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/jackedengineer/twixt/internal/email"
	"github.com/jackedengineer/twixt/internal/fault"
	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/metadata"
)

type emails struct {
	svc *email.Service
	log *slog.Logger
}

type emailEventJSON struct {
	ID         string           `json:"id"`
	Object     string           `json:"object"`
	Type       string           `json:"type"`
	Recipient  *string          `json:"recipient"`
	Bounce     *email.Bounce    `json:"bounce,omitempty"`
	Complaint  *email.Complaint `json:"complaint,omitempty"`
	OccurredAt time.Time        `json:"occurred_at"`
}

type emailJSON struct {
	ID        string            `json:"id"`
	Object    string            `json:"object"`
	Mode      string            `json:"mode"`
	Status    string            `json:"status"`
	From      string            `json:"from"`
	To        []string          `json:"to"`
	Cc        []string          `json:"cc"`
	Bcc       []string          `json:"bcc"`
	ReplyTo   []string          `json:"reply_to"`
	Subject   string            `json:"subject"`
	Tags      []string          `json:"tags"`
	Metadata  map[string]string `json:"metadata"`
	Events    []emailEventJSON  `json:"events"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

type emailContentJSON struct {
	Object  string            `json:"object"`
	EmailID string            `json:"email_id"`
	HTML    *string           `json:"html"`
	Text    *string           `json:"text"`
	Headers map[string]string `json:"headers"`
}

type emailListJSON struct {
	Object  string      `json:"object"`
	Data    []emailJSON `json:"data"`
	HasMore bool        `json:"has_more"`
}

func (h emails) send(w http.ResponseWriter, r *http.Request) {
	// Address fields accept one string or an array, so they are decoded by
	// hand to give a precise error either way.
	var body struct {
		From     string            `json:"from"`
		To       json.RawMessage   `json:"to"`
		Cc       json.RawMessage   `json:"cc"`
		Bcc      json.RawMessage   `json:"bcc"`
		ReplyTo  json.RawMessage   `json:"reply_to"`
		Subject  string            `json:"subject"`
		HTML     string            `json:"html"`
		Text     string            `json:"text"`
		Headers  map[string]string `json:"headers"`
		Tags     []string          `json:"tags"`
		Metadata map[string]string `json:"metadata"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	p := email.SendParams{From: body.From, Subject: body.Subject, HTML: body.HTML, Text: body.Text, Headers: body.Headers, Tags: body.Tags, Metadata: body.Metadata}
	for _, f := range []struct {
		name string
		raw  json.RawMessage
		dst  *[]string
	}{{"to", body.To, &p.To}, {"cc", body.Cc, &p.Cc}, {"bcc", body.Bcc, &p.Bcc}, {"reply_to", body.ReplyTo, &p.ReplyTo}} {
		list, ierr := stringOrList(f.raw, f.name)
		if ierr != nil {
			writeCommonError(w, r, ierr)
			return
		}
		*f.dst = list
	}

	e, err := h.svc.Send(r.Context(), scope(r), p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, emailToJSON(e))
}

func (h emails) get(w http.ResponseWriter, r *http.Request) {
	e, err := h.svc.Get(r.Context(), scope(r), chi.URLParam(r, "id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, emailToJSON(e))
}

// content returns the body separately from the email object, so listing
// and polling emails never moves megabytes of HTML.
func (h emails) content(w http.ResponseWriter, r *http.Request) {
	e, err := h.svc.Get(r.Context(), scope(r), chi.URLParam(r, "id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := emailContentJSON{Object: "email_content", EmailID: e.ID, HTML: e.Html, Text: e.TextBody, Headers: map[string]string{}}
	_ = json.Unmarshal(e.Headers, &out.Headers) // written by us as a string map
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h emails) list(w http.ResponseWriter, r *http.Request) {
	limit, ok := pageLimit(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	p := email.ListParams{Status: q.Get("status"), StartingAfter: q.Get("starting_after"), Limit: limit}
	switch p.Status {
	case "", email.StatusQueued, email.StatusSent, email.StatusDelivered, email.StatusBounced, email.StatusComplained, email.StatusFailed:
	default:
		httpx.WriteError(w, r, invalidParam("status", "status is not an email status.", "Use queued, sent, delivered, bounced, complained or failed."))
		return
	}
	page, hasMore, err := h.svc.List(r.Context(), scope(r), p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := emailListJSON{Object: "list", Data: make([]emailJSON, len(page)), HasMore: hasMore}
	for i, e := range page {
		out.Data[i] = emailToJSON(e)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h emails) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case writeCommonError(w, r, err):
	case errors.Is(err, email.ErrNotFound):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusNotFound, Type: httpx.TypeNotFound, Code: "email_not_found", Param: "id",
			Message:    "No email with this id exists in this project and mode.",
			Suggestion: "Check the id, and that you are using a key for the same project and the same mode (test or live) that sent it.",
		})
	default:
		writeInternalError(w, r, h.log, "email request failed", err)
	}
}

// stringOrList decodes a field that may be one string or an array of them.
func stringOrList(raw json.RawMessage, param string) ([]string, *fault.Input) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}, nil
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		return many, nil
	}
	return nil, &fault.Input{Code: "parameter_invalid", Param: param,
		Message:    param + " must be an email address or an array of email addresses.",
		Suggestion: `Send "asha@example.com" or ["asha@example.com", "ravi@example.com"].`}
}

func emailToJSON(e email.Email) emailJSON {
	out := emailJSON{
		ID: e.ID, Object: "email", Mode: e.Mode, Status: e.Status,
		From: e.FromAddress, To: e.ToAddresses, Cc: e.Cc, Bcc: e.Bcc, ReplyTo: e.ReplyTo,
		Subject: e.Subject, Tags: e.Tags, Metadata: metadata.Decode(e.Metadata),
		Events:    make([]emailEventJSON, len(e.Events)),
		CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
	for i, ev := range e.Events {
		j := emailEventJSON{ID: ev.ID, Object: "email_event", Type: ev.Type, Recipient: ev.Recipient, OccurredAt: ev.OccurredAt}
		if len(ev.Detail) > 0 {
			var d email.Detail
			_ = json.Unmarshal(ev.Detail, &d) // written by the email package
			j.Bounce, j.Complaint = d.Bounce, d.Complaint
		}
		out.Events[i] = j
	}
	return out
}
