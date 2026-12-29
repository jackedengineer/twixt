package api

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/money"
	"github.com/jackedengineer/twixt/internal/payment"
	"github.com/jackedengineer/twixt/internal/razorpay"
	"github.com/jackedengineer/twixt/internal/store"
)

// topUps lets a signed-in person add money to a project's wallet. There is
// no /v1 equivalent: a program holding an API key cannot spend a person's
// money.
type topUps struct {
	svc *payment.Service
	log *slog.Logger
}

type topUpJSON struct {
	ID        string       `json:"id"`
	Object    string       `json:"object"`
	Status    string       `json:"status"`
	Amount    money.Amount `json:"amount"`
	CreatedAt time.Time    `json:"created_at"`
	PaidAt    *time.Time   `json:"paid_at"`
	// Checkout is what the browser needs to open the payment window; only
	// in the response that creates the top-up.
	Checkout *checkoutJSON `json:"checkout,omitempty"`
}

type checkoutJSON struct {
	KeyID       string `json:"key_id"`
	OrderID     string `json:"order_id"`
	AmountPaise int64  `json:"amount_paise"`
	Currency    string `json:"currency"`
}

func topUpOut(t store.TopUp) topUpJSON {
	return topUpJSON{ID: t.ID, Object: "top_up", Status: t.Status, Amount: money.FromMicros(t.AmountMicros), CreatedAt: t.CreatedAt, PaidAt: t.PaidAt}
}

// options says whether money can be added, and how much at once.
func (h topUps) options(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"object": "top_up_options", "available": h.svc.Enabled(),
		"minimum": money.FromMicros(payment.MinMicros), "maximum": money.FromMicros(payment.MaxMicros),
	})
}

func (h topUps) create(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Amount string `json:"amount"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	micros, err := money.ParseRupees(body.Amount)
	if err != nil {
		writeTopUpAmountError(w, r)
		return
	}
	t, err := h.svc.Start(r.Context(), scope(r).ProjectID, sessionFrom(r).UserID, micros)
	switch {
	case errors.Is(err, payment.ErrDisabled):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusForbidden, Type: httpx.TypePermission, Code: "top_ups_unavailable",
			Message: "Money cannot be added online yet.", Suggestion: "Ask Twixt to add money to your wallet.",
		})
	case errors.Is(err, payment.ErrAmount):
		writeTopUpAmountError(w, r)
	case errors.Is(err, payment.ErrTooMany):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusTooManyRequests, Type: httpx.TypeRateLimit, Code: "top_up_limit_reached",
			Message: "Too many payments were started and not finished.", Suggestion: "Wait an hour, then try again. Nothing was charged for the unfinished ones.",
		})
	case errors.Is(err, payment.ErrProvider):
		h.log.ErrorContext(r.Context(), "payment order failed", "request_id", httpx.RequestID(r.Context()), "error", err)
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusBadGateway, Type: httpx.TypeAPI, Code: "payment_provider_unavailable",
			Message: "The payment provider did not respond.", Suggestion: "Nothing was charged. Try again in a minute.",
		})
	case err != nil:
		if !writeCommonError(w, r, err) {
			writeInternalError(w, r, h.log, "start top-up failed", err)
		}
	default:
		out := topUpOut(t)
		out.Checkout = &checkoutJSON{KeyID: h.svc.KeyID(), OrderID: t.ProviderOrderID, AmountPaise: t.AmountMicros / 10_000, Currency: "INR"}
		httpx.WriteJSON(w, http.StatusCreated, out)
	}
}

// check looks at a top-up now. The browser calls it when the payment window
// says it is done; what the browser says is not believed, only acted on.
func (h topUps) check(w http.ResponseWriter, r *http.Request) {
	t, err := h.svc.Check(r.Context(), scope(r).ProjectID, chi.URLParam(r, "id"))
	switch {
	case errors.Is(err, payment.ErrNotFound):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusNotFound, Type: httpx.TypeNotFound, Code: "top_up_not_found", Param: "id",
			Message: "No top-up with this id exists in this project.", Suggestion: "Check that you are looking at the right project.",
		})
	case err != nil:
		writeInternalError(w, r, h.log, "check top-up failed", err)
	default:
		httpx.WriteJSON(w, http.StatusOK, topUpOut(t))
	}
}

func writeTopUpAmountError(w http.ResponseWriter, r *http.Request) {
	httpx.WriteError(w, r, invalidParam("amount", "amount must be from 100 to 10000 rupees, in whole paise.", "Send a decimal string of rupees, such as \"500\"."))
}

// razorpayWebhook receives events from the payment provider. An answer
// other than 2xx makes the provider send the event again.
func razorpayWebhook(svc *payment.Service, secret string, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			httpx.WriteError(w, r, httpx.ErrBodyTooLarge)
			return
		}
		e, err := razorpay.ParseEvent(body, r.Header.Get("X-Razorpay-Signature"), secret)
		if errors.Is(err, razorpay.ErrBadSignature) {
			log.WarnContext(r.Context(), "payment webhook refused", "request_id", httpx.RequestID(r.Context()), "error", err)
			httpx.WriteError(w, r, httpx.Error{
				Status: http.StatusBadRequest, Type: httpx.TypeInvalidRequest, Code: "invalid_signature",
				Message: "This webhook is not signed with the expected secret.", Suggestion: "Check that the webhook secret set at the payment provider matches the one Twixt is configured with.",
			})
			return
		}
		if err != nil {
			writeInternalError(w, r, log, "payment webhook not understood", err)
			return
		}
		if err := svc.Notice(r.Context(), e); err != nil {
			writeInternalError(w, r, log, "payment webhook failed", err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}
