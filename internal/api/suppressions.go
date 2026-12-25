package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/jackedengineer/twixt/internal/email"
	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/store"
)

type suppressionJSON struct {
	ID             string    `json:"id"`
	Object         string    `json:"object"`
	Mode           string    `json:"mode"`
	Email          string    `json:"email"`
	Reason         string    `json:"reason"`
	EmailID        *string   `json:"email_id"`
	VerificationID *string   `json:"verification_id"`
	CreatedAt      time.Time `json:"created_at"`
}

func suppressionToJSON(s store.Suppression) suppressionJSON {
	return suppressionJSON{ID: s.ID, Object: "suppression", Mode: s.Mode, Email: s.Address, Reason: s.Reason, EmailID: s.EmailID, VerificationID: s.VerificationID, CreatedAt: s.CreatedAt}
}

func (h emails) suppress(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email string `json:"email"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	s, created, err := h.svc.Suppress(r.Context(), scope(r), body.Email)
	if err != nil {
		h.failSuppression(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, suppressionToJSON(s))
}

func (h emails) listSuppressions(w http.ResponseWriter, r *http.Request) {
	limit, ok := pageLimit(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	rows, hasMore, err := h.svc.Suppressions(r.Context(), scope(r), email.SuppressionListParams{
		Address: q.Get("email"), StartingAfter: q.Get("starting_after"), Limit: limit,
	})
	if err != nil {
		h.failSuppression(w, r, err)
		return
	}
	data := make([]suppressionJSON, len(rows))
	for i, s := range rows {
		data[i] = suppressionToJSON(s)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data, "has_more": hasMore})
}

func (h emails) unsuppress(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := h.svc.Unsuppress(r.Context(), scope(r), id); err != nil {
		h.failSuppression(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": id, "object": "suppression", "deleted": true})
}

func (h emails) failSuppression(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case writeCommonError(w, r, err):
	case errors.Is(err, email.ErrSuppressionNotFound):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusNotFound, Type: httpx.TypeNotFound, Code: "suppression_not_found", Param: "id",
			Message:    "No suppression with this id exists in this project and mode.",
			Suggestion: "Find it with GET /v1/suppressions?email=the-address. Test and live mode have separate suppressions.",
		})
	default:
		writeInternalError(w, r, h.log, "suppression request failed", err)
	}
}
