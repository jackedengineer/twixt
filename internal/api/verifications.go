package api

import (
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/verify"
)

type verifications struct {
	svc *verify.Service
	log *slog.Logger
}

type checkJSON struct {
	Object            string      `json:"object"`
	Valid             bool        `json:"valid"`
	Reason            *string     `json:"reason"`
	AttemptsRemaining int32       `json:"attempts_remaining"`
	Verification      verify.Wire `json:"verification"`
}

type listJSON struct {
	Object  string        `json:"object"`
	Data    []verify.Wire `json:"data"`
	HasMore bool          `json:"has_more"`
}

func (h verifications) create(w http.ResponseWriter, r *http.Request) {
	var body struct {
		To         *verify.WireAddress `json:"to"`
		Channels   []string            `json:"channels"`
		CodeLength int                 `json:"code_length"`
		ExpiresIn  int                 `json:"expires_in"`
		Metadata   map[string]string   `json:"metadata"`
		IPAddress  string              `json:"ip_address"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	p := verify.CreateParams{Channels: body.Channels, CodeLength: body.CodeLength, ExpiresIn: body.ExpiresIn, Metadata: body.Metadata, IPAddress: body.IPAddress}
	if body.To != nil {
		p.Phone, p.Email = body.To.PhoneNumber, body.To.Email
	}
	v, created, err := h.svc.Create(r.Context(), scope(r), p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, verify.ToWire(v))
}

func (h verifications) get(w http.ResponseWriter, r *http.Request) {
	v, err := h.svc.Get(r.Context(), scope(r), chi.URLParam(r, "id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, verify.ToWire(v))
}

func (h verifications) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, ok := pageLimit(w, r)
	if !ok {
		return
	}
	p := verify.ListParams{Status: q.Get("status"), StartingAfter: q.Get("starting_after"), Limit: limit}
	switch p.Status {
	case "", verify.StatusPending, verify.StatusVerified, verify.StatusFailed, verify.StatusExpired, verify.StatusCanceled, verify.StatusBlocked:
	default:
		httpx.WriteError(w, r, invalidParam("status", "status is not a verification status.", "Use pending, verified, failed, expired, canceled or blocked."))
		return
	}
	page, hasMore, err := h.svc.List(r.Context(), scope(r), p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := listJSON{Object: "list", Data: make([]verify.Wire, len(page)), HasMore: hasMore}
	for i, v := range page {
		out.Data[i] = verify.ToWire(v)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h verifications) check(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	res, err := h.svc.Check(r.Context(), scope(r), chi.URLParam(r, "id"), strings.TrimSpace(body.Code))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := checkJSON{Object: "verification_check", Valid: res.Valid, Verification: verify.ToWire(res.Verification)}
	out.AttemptsRemaining = out.Verification.Checks.Remaining
	if !res.Valid {
		out.Reason = &res.Reason
	}
	// A wrong code is a normal answer to the question that was asked, so it
	// is a 200. Errors are reserved for requests that could not be answered.
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h verifications) resend(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Channel string `json:"channel"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	v, err := h.svc.Resend(r.Context(), scope(r), chi.URLParam(r, "id"), body.Channel)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, verify.ToWire(v))
}

func (h verifications) cancel(w http.ResponseWriter, r *http.Request) {
	v, err := h.svc.Cancel(r.Context(), scope(r), chi.URLParam(r, "id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, verify.ToWire(v))
}

// fail maps a service error to the public error contract.
func (h verifications) fail(w http.ResponseWriter, r *http.Request, err error) {
	if writeCommonError(w, r, err) {
		return
	}
	var rate *verify.RateError
	switch {
	case errors.As(err, &rate):
		e := rateErrors[rate.Code]
		if rate.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(rate.RetryAfter.Seconds()))))
		}
		httpx.WriteError(w, r, e)
	case errors.Is(err, verify.ErrNotFound):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusNotFound, Type: httpx.TypeNotFound, Code: "verification_not_found", Param: "id",
			Message:    "No verification with this id exists in this project and mode.",
			Suggestion: "Check the id, and that you are using a key for the same project and the same mode (test or live) that created it.",
		})
	case errors.Is(err, verify.ErrLiveNeedsEmail):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusForbidden, Type: httpx.TypePermission, Code: "live_mode_unavailable", Param: "to.email",
			Message:    "A live verification needs an email address: codes cannot be sent by SMS or WhatsApp in live mode yet.",
			Suggestion: "Include to.email and the code is sent there. To try SMS or WhatsApp, use a test key (sk_test_...), which sends nothing and costs nothing.",
		})
	case errors.Is(err, verify.ErrNotPending):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusConflict, Type: httpx.TypeConflict, Code: "verification_not_pending",
			Message:    "This verification has already ended, so it cannot be changed.",
			Suggestion: "Read the verification to see its status, or create a new one.",
		})
	default:
		writeInternalError(w, r, h.log, "verification request failed", err)
	}
}

var rateErrors = map[string]httpx.Error{
	"resend_too_soon": {
		Status: http.StatusTooManyRequests, Type: httpx.TypeRateLimit, Code: "resend_too_soon",
		Message:    "A code was sent to this recipient a moment ago.",
		Suggestion: "Wait until the verification's resend_available_at, or the Retry-After header, then try again.",
	},
	"max_sends_reached": {
		Status: http.StatusTooManyRequests, Type: httpx.TypeRateLimit, Code: "max_sends_reached",
		Message:    "This verification has sent the maximum number of messages.",
		Suggestion: "Ask the user to enter a code they already received, or wait for the verification to expire and create a new one.",
	},
	"ip_rate_limited": {
		Status: http.StatusTooManyRequests, Type: httpx.TypeRateLimit, Code: "ip_rate_limited",
		Message:    "Too many verifications have been started from this ip_address in the last hour.",
		Suggestion: "Do not retry for this user now; show them a message to try again later. If real users are being refused, check that ip_address is each end user's own address and not your server's or proxy's.",
	},
	"recipient_rate_limited": {
		Status: http.StatusTooManyRequests, Type: httpx.TypeRateLimit, Code: "recipient_rate_limited",
		Message:    "Too many messages have been sent to this recipient in the last hour.",
		Suggestion: "Wait before trying again. This limit protects recipients from floods and your wallet from abuse.",
	},
}
