package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/verify"
)

type verifications struct {
	svc *verify.Service
	log *slog.Logger
}

// Wire types. Field order here is the order clients see.

type addressJSON struct {
	PhoneNumber string `json:"phone_number,omitempty"`
	Email       string `json:"email,omitempty"`
}

type moneyJSON struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

type attemptJSON struct {
	ID          string     `json:"id"`
	Object      string     `json:"object"`
	Channel     string     `json:"channel"`
	Status      string     `json:"status"`
	Reason      *string    `json:"reason"`
	Cost        moneyJSON  `json:"cost"`
	SentAt      *time.Time `json:"sent_at"`
	DeliveredAt *time.Time `json:"delivered_at"`
	CreatedAt   time.Time  `json:"created_at"`
}

type checksJSON struct {
	Failed    int32 `json:"failed"`
	Remaining int32 `json:"remaining"`
}

type verificationJSON struct {
	ID                string            `json:"id"`
	Object            string            `json:"object"`
	Mode              string            `json:"mode"`
	Status            string            `json:"status"`
	Reason            *string           `json:"reason"`
	To                addressJSON       `json:"to"`
	Channels          []string          `json:"channels"`
	CodeLength        int32             `json:"code_length"`
	VerifiedTo        *addressJSON      `json:"verified_to"`
	VerifiedChannel   *string           `json:"verified_channel"`
	Checks            checksJSON        `json:"checks"`
	Attempts          []attemptJSON     `json:"attempts"`
	Cost              moneyJSON         `json:"cost"`
	Metadata          map[string]string `json:"metadata"`
	ResendAvailableAt *time.Time        `json:"resend_available_at"`
	ExpiresAt         time.Time         `json:"expires_at"`
	VerifiedAt        *time.Time        `json:"verified_at"`
	CreatedAt         time.Time         `json:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at"`
}

type checkJSON struct {
	Object            string           `json:"object"`
	Valid             bool             `json:"valid"`
	Reason            *string          `json:"reason"`
	AttemptsRemaining int32            `json:"attempts_remaining"`
	Verification      verificationJSON `json:"verification"`
}

type listJSON struct {
	Object  string             `json:"object"`
	Data    []verificationJSON `json:"data"`
	HasMore bool               `json:"has_more"`
}

func (h verifications) create(w http.ResponseWriter, r *http.Request) {
	var body struct {
		To         *addressJSON      `json:"to"`
		Channels   []string          `json:"channels"`
		CodeLength int               `json:"code_length"`
		ExpiresIn  int               `json:"expires_in"`
		Metadata   map[string]string `json:"metadata"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	p := verify.CreateParams{Channels: body.Channels, CodeLength: body.CodeLength, ExpiresIn: body.ExpiresIn, Metadata: body.Metadata}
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
	httpx.WriteJSON(w, status, toJSON(v))
}

func (h verifications) get(w http.ResponseWriter, r *http.Request) {
	v, err := h.svc.Get(r.Context(), scope(r), chi.URLParam(r, "id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toJSON(v))
}

func (h verifications) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p := verify.ListParams{Status: q.Get("status"), StartingAfter: q.Get("starting_after"), Limit: 20}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			httpx.WriteError(w, r, invalidParam("limit", "limit must be a whole number from 1 to 100.", "Leave it out to get 20 results."))
			return
		}
		p.Limit = n
	}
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
	out := listJSON{Object: "list", Data: make([]verificationJSON, len(page)), HasMore: hasMore}
	for i, v := range page {
		out.Data[i] = toJSON(v)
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
	out := checkJSON{Object: "verification_check", Valid: res.Valid, Verification: toJSON(res.Verification)}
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
	httpx.WriteJSON(w, http.StatusOK, toJSON(v))
}

func (h verifications) cancel(w http.ResponseWriter, r *http.Request) {
	v, err := h.svc.Cancel(r.Context(), scope(r), chi.URLParam(r, "id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toJSON(v))
}

// scope is the tenant for this request. Routes using it sit behind
// auth.Require, so a principal is always present.
func scope(r *http.Request) verify.Scope {
	p, _ := auth.From(r.Context())
	return verify.Scope{ProjectID: p.ProjectID, Mode: p.Mode}
}

func invalidParam(param, message, suggestion string) httpx.Error {
	return httpx.Error{Status: http.StatusBadRequest, Type: httpx.TypeInvalidRequest, Code: "parameter_invalid", Param: param, Message: message, Suggestion: suggestion}
}

// fail maps a service error to the public error contract.
func (h verifications) fail(w http.ResponseWriter, r *http.Request, err error) {
	var in *verify.InputError
	var rate *verify.RateError
	switch {
	case errors.As(err, &in):
		httpx.WriteError(w, r, httpx.Error{Status: http.StatusBadRequest, Type: httpx.TypeInvalidRequest, Code: in.Code, Param: in.Param, Message: in.Message, Suggestion: in.Suggestion})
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
	case errors.Is(err, verify.ErrNotPending):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusConflict, Type: httpx.TypeConflict, Code: "verification_not_pending",
			Message:    "This verification has already ended, so it cannot be changed.",
			Suggestion: "Read the verification to see its status, or create a new one.",
		})
	case errors.Is(err, verify.ErrLiveUnavailable):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusForbidden, Type: httpx.TypePermission, Code: "live_mode_unavailable",
			Message:    "Live sending is not available yet.",
			Suggestion: "Use a test key (sk_test_...). Test mode behaves like live mode but sends nothing and costs nothing.",
		})
	default:
		h.log.ErrorContext(r.Context(), "verification request failed", "request_id", httpx.RequestID(r.Context()), "error", err)
		httpx.WriteError(w, r, httpx.ErrInternal)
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
	"recipient_rate_limited": {
		Status: http.StatusTooManyRequests, Type: httpx.TypeRateLimit, Code: "recipient_rate_limited",
		Message:    "Too many messages have been sent to this recipient in the last hour.",
		Suggestion: "Wait before trying again. This limit protects recipients from floods and your wallet from abuse.",
	},
}

func toJSON(v verify.Verification) verificationJSON {
	out := verificationJSON{
		ID: v.ID, Object: "verification", Mode: v.Mode, Status: v.Status, Reason: v.Reason,
		To:       addressJSON{PhoneNumber: derefStr(v.ToPhone), Email: derefStr(v.ToEmail)},
		Channels: v.Channels, CodeLength: v.CodeLength, VerifiedChannel: v.VerifiedChannel,
		Checks:            checksJSON{Failed: v.FailedChecks, Remaining: max(0, verify.MaxFailedChecks-v.FailedChecks)},
		Attempts:          make([]attemptJSON, len(v.Attempts)),
		Metadata:          map[string]string{},
		ResendAvailableAt: v.ResendAvailableAt(),
		ExpiresAt:         v.ExpiresAt, VerifiedAt: v.VerifiedAt, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt,
	}
	if v.Status != verify.StatusPending {
		out.Checks.Remaining = 0
	}
	// Name exactly the address that was proven, and nothing else.
	switch derefStr(v.VerifiedAddress) {
	case verify.AddressPhone:
		out.VerifiedTo = &addressJSON{PhoneNumber: derefStr(v.ToPhone)}
	case verify.AddressEmail:
		out.VerifiedTo = &addressJSON{Email: derefStr(v.ToEmail)}
	}
	_ = json.Unmarshal(v.Metadata, &out.Metadata) // written by us as a string map
	var total int64
	for i, a := range v.Attempts {
		out.Attempts[i] = attemptJSON{
			ID: a.ID, Object: "verification_attempt", Channel: a.Channel, Status: a.Status, Reason: a.Reason,
			Cost: money(a.CostMicros), SentAt: a.SentAt, DeliveredAt: a.DeliveredAt, CreatedAt: a.CreatedAt,
		}
		total += a.CostMicros
	}
	out.Cost = money(total)
	return out
}

// money renders micro-rupees as a decimal string. Prices can be fractions
// of a paisa, which a minor-unit integer cannot express, and a JSON number
// would invite floating-point arithmetic on money.
func money(micros int64) moneyJSON {
	s := strconv.FormatInt(micros/1_000_000, 10) + "." + leftPad(strconv.FormatInt(micros%1_000_000, 10), 6)
	for strings.HasSuffix(s, "0") && len(s)-strings.IndexByte(s, '.') > 3 {
		s = s[:len(s)-1]
	}
	return moneyJSON{Amount: s, Currency: "INR"}
}

func leftPad(s string, n int) string {
	return strings.Repeat("0", max(0, n-len(s))) + s
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
