package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/jackedengineer/twixt/internal/domain"
	"github.com/jackedengineer/twixt/internal/httpx"
)

type domains struct {
	svc *domain.Service
	log *slog.Logger
}

func (h domains) create(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	d, created, err := h.svc.Create(r.Context(), scope(r), body.Name)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, domain.ToWire(d))
}

func (h domains) get(w http.ResponseWriter, r *http.Request) {
	d, err := h.svc.Get(r.Context(), scope(r), chi.URLParam(r, "id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, domain.ToWire(d))
}

func (h domains) list(w http.ResponseWriter, r *http.Request) {
	rows, err := h.svc.List(r.Context(), scope(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	data := make([]domain.Wire, len(rows))
	for i, d := range rows {
		data[i] = domain.ToWire(d)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data, "has_more": false})
}

func (h domains) verify(w http.ResponseWriter, r *http.Request) {
	d, err := h.svc.Verify(r.Context(), scope(r), chi.URLParam(r, "id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, domain.ToWire(d))
}

func (h domains) delete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := h.svc.Delete(r.Context(), scope(r), id); err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": id, "object": "domain", "deleted": true})
}

func (h domains) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case writeCommonError(w, r, err):
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusNotFound, Type: httpx.TypeNotFound, Code: "domain_not_found", Param: "id",
			Message:    "No domain with this id exists in this project and mode.",
			Suggestion: "List your domains with GET /v1/domains. Test and live mode have separate domains.",
		})
	case errors.Is(err, domain.ErrTaken):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusConflict, Type: httpx.TypeConflict, Code: "domain_taken", Param: "name",
			Message:    "This domain is registered to another project.",
			Suggestion: "A domain can belong to one project. Delete it from the other project first, or use a subdomain such as mail.acme.example. If you do not recognise the other project, contact support.",
		})
	case errors.Is(err, domain.ErrLimitReached):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusConflict, Type: httpx.TypeConflict, Code: "domain_limit_reached",
			Message:    "This project already has the maximum of 10 domains in this mode.",
			Suggestion: "Delete a domain you no longer send from with DELETE /v1/domains/{id}, then try again.",
		})
	default:
		writeInternalError(w, r, h.log, "domain request failed", err)
	}
}
