package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/fault"
	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/session"
)

// scope is the tenant for this request. Routes using it sit behind
// auth.Require, so a principal is always present.
func scope(r *http.Request) auth.Principal {
	p, _ := auth.From(r.Context())
	return p
}

func invalidParam(param, message, suggestion string) httpx.Error {
	return httpx.Error{Status: http.StatusBadRequest, Type: httpx.TypeInvalidRequest, Code: "parameter_invalid", Param: param, Message: message, Suggestion: suggestion}
}

// writeCommonError answers the errors every product can return, and reports
// whether it did. Anything it does not recognise is the caller's to map.
func writeCommonError(w http.ResponseWriter, r *http.Request, err error) bool {
	var in *fault.Input
	switch {
	case errors.As(err, &in):
		httpx.WriteError(w, r, httpx.Error{Status: http.StatusBadRequest, Type: httpx.TypeInvalidRequest, Code: in.Code, Param: in.Param, Message: in.Message, Suggestion: in.Suggestion})
	case errors.Is(err, fault.ErrLiveUnavailable):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusForbidden, Type: httpx.TypePermission, Code: "live_mode_unavailable",
			Message:    "Live sending is not available yet.",
			Suggestion: "Use a test key (sk_test_...). Test mode behaves like live mode but sends nothing and costs nothing.",
		})
	case errors.Is(err, fault.ErrProjectNotLive):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusForbidden, Type: httpx.TypePermission, Code: "project_not_live",
			Message:    "This project is not approved for live sending yet.",
			Suggestion: "Keep building with a test key (sk_test_...). Twixt approves each project for live sending; the live field of GET /v1/balance shows whether yours is approved.",
		})
	case errors.Is(err, fault.ErrInsufficientBalance):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusPaymentRequired, Type: httpx.TypePayment, Code: "insufficient_balance",
			Message:    "The wallet balance does not cover this message.",
			Suggestion: "Add money to the wallet, then send the same request again; the same Idempotency-Key can be reused. GET /v1/balance shows what is available.",
		})
	case errors.Is(err, fault.ErrSpendCapReached):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusTooManyRequests, Type: httpx.TypeRateLimit, Code: "daily_spend_limit_reached",
			Message:    "This message would take today's live spend over the project's daily limit.",
			Suggestion: "The limit resets at midnight India time. If this traffic is expected, ask Twixt to raise the limit; if not, check for abuse of your sign-up or sending flow.",
		})
	default:
		return false
	}
	return true
}

// writeInternalError logs err and answers 500 without revealing it.
func writeInternalError(w http.ResponseWriter, r *http.Request, log *slog.Logger, what string, err error) {
	log.ErrorContext(r.Context(), what, "request_id", httpx.RequestID(r.Context()), "error", err)
	httpx.WriteError(w, r, httpx.ErrInternal)
}

// pageLimit reads the limit query parameter, writing the error itself when
// it is out of range.
func pageLimit(w http.ResponseWriter, r *http.Request) (int, bool) {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return 20, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 100 {
		httpx.WriteError(w, r, invalidParam("limit", "limit must be a whole number from 1 to 100.", "Leave it out to get 20 results."))
		return 0, false
	}
	return n, true
}

func contextWithSession(ctx context.Context, s session.Session) context.Context {
	return context.WithValue(ctx, sessionCtxKey{}, s)
}

// sessionFrom returns the signed-in user. Routes using it sit behind
// requireSession.
func sessionFrom(r *http.Request) session.Session {
	s, _ := r.Context().Value(sessionCtxKey{}).(session.Session)
	return s
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
