package api

import (
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/money"
	"github.com/jackedengineer/twixt/internal/operator"
)

// admin serves the operators' screens. Its routes sit behind
// requireOperator, and are the only ones that reach across projects.
type admin struct {
	svc *operator.Service
	log *slog.Logger
}

// requireOperator lets operators through. To anyone else the routes do not
// exist, so that nobody learns of them by trying.
func (d dashboard) requireOperator(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !d.operator.Allows(sessionFrom(r).Email) {
			httpx.WriteError(w, r, httpx.ErrNotFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a admin) summary(w http.ResponseWriter, r *http.Request) {
	s, err := a.svc.Summary(r.Context())
	if err != nil {
		writeInternalError(w, r, a.log, "admin summary failed", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, s)
}

func (a admin) list(w http.ResponseWriter, r *http.Request) {
	limit, ok := pageLimit(w, r)
	if !ok {
		return
	}
	query := r.URL.Query().Get("q")
	if utf8.RuneCountInString(query) > 100 || !utf8.ValidString(query) {
		httpx.WriteError(w, r, invalidParam("q", "q must be at most 100 characters.", "Search for part of a name or an address."))
		return
	}
	projects, more, err := a.svc.Projects(r.Context(), query, r.URL.Query().Get("starting_after"), limit)
	switch {
	case errors.Is(err, operator.ErrNoProject):
		httpx.WriteError(w, r, invalidParam("starting_after", "No project has this id.", "Use the id of the last project on the previous page."))
		return
	case err != nil:
		writeInternalError(w, r, a.log, "admin list projects failed", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"object": "list", "data": projects, "has_more": more})
}

var creditReference = regexp.MustCompile(`^[A-Za-z0-9_-]{8,40}$`)

func (a admin) credit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Amount    string `json:"amount"`
		Reference string `json:"reference"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if !creditReference.MatchString(body.Reference) {
		httpx.WriteError(w, r, invalidParam("reference", "reference must be 8 to 40 letters, digits, dashes or underscores.", "Use a new random value for each credit."))
		return
	}
	micros, err := money.ParseRupees(body.Amount)
	if err != nil {
		httpx.WriteError(w, r, errCreditAmount)
		return
	}
	p, err := a.svc.Credit(r.Context(), sessionFrom(r).UserID, chi.URLParam(r, "project_id"), micros, body.Reference)
	a.answer(w, r, p, err, errCreditAmount)
}

func (a admin) suspend(w http.ResponseWriter, r *http.Request) {
	p, err := a.svc.Suspend(r.Context(), sessionFrom(r).UserID, chi.URLParam(r, "project_id"))
	a.answer(w, r, p, err, httpx.Error{})
}

func (a admin) resume(w http.ResponseWriter, r *http.Request) {
	p, err := a.svc.Resume(r.Context(), sessionFrom(r).UserID, chi.URLParam(r, "project_id"))
	a.answer(w, r, p, err, httpx.Error{})
}

func (a admin) spendLimit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Amount string `json:"amount"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	micros, err := money.ParseRupees(body.Amount)
	if err != nil {
		httpx.WriteError(w, r, errLimitAmount)
		return
	}
	p, err := a.svc.SetSpendLimit(r.Context(), sessionFrom(r).UserID, chi.URLParam(r, "project_id"), micros)
	a.answer(w, r, p, err, errLimitAmount)
}

var (
	errCreditAmount = invalidParam("amount", "amount must be above 0 and at most 1000 rupees, in whole paise.", "Send rupees as a decimal string, such as \"50\".")
	errLimitAmount  = invalidParam("amount", "amount must be from 0 to 10000 rupees.", "Send rupees as a decimal string, such as \"100\".")
)

// answer writes a changed project, or why it could not be changed.
// badAmount is the answer to an amount out of range.
func (a admin) answer(w http.ResponseWriter, r *http.Request, p operator.Project, err error, badAmount httpx.Error) {
	switch {
	case err == nil:
		httpx.WriteJSON(w, http.StatusOK, p)
	case errors.Is(err, operator.ErrNoProject):
		httpx.WriteError(w, r, errProjectNotFound)
	case errors.Is(err, operator.ErrAmount):
		httpx.WriteError(w, r, badAmount)
	case errors.Is(err, operator.ErrReferenceReused):
		httpx.WriteError(w, r, invalidParam("reference", "This reference was already used for a different amount.", "The first credit was added. Reload the project to see it, and use a new reference to add another."))
	default:
		writeInternalError(w, r, a.log, "admin change failed", err)
	}
}
