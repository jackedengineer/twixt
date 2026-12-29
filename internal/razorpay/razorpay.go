// Package razorpay is a client for the few Razorpay calls Twixt makes:
// create an order, see what was paid for it, capture and refund.
package razorpay

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultURL is Razorpay's API.
const DefaultURL = "https://api.razorpay.com"

const (
	// timeout bounds each call. A person may be waiting for the answer.
	timeout = 10 * time.Second
	// maxResponse is far more than any response read here.
	maxResponse = 1 << 20
)

// Payment statuses.
const (
	PaymentAuthorized = "authorized"
	PaymentCaptured   = "captured"
	PaymentRefunded   = "refunded"
)

// Refund statuses.
const (
	RefundProcessed = "processed"
	RefundFailed    = "failed"
)

// Client calls the Razorpay API.
type Client struct {
	keyID, keySecret, base string
	http                   *http.Client
}

// New returns a client. An empty base means DefaultURL.
func New(keyID, keySecret, base string) *Client {
	if base == "" {
		base = DefaultURL
	}
	return &Client{keyID: keyID, keySecret: keySecret, base: strings.TrimRight(base, "/"), http: &http.Client{
		Timeout: timeout,
		// The API never redirects, and following one would send the
		// credentials somewhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// KeyID is the public half of the credentials, which Checkout needs.
func (c *Client) KeyID() string { return c.keyID }

// Order is a request to pay. Amounts are in paise throughout.
type Order struct {
	ID     string `json:"id"`
	Amount int64  `json:"amount"`
}

// Payment is one attempt to pay an order.
type Payment struct {
	ID             string `json:"id"`
	OrderID        string `json:"order_id"`
	Amount         int64  `json:"amount"`
	AmountRefunded int64  `json:"amount_refunded"`
	Currency       string `json:"currency"`
	Status         string `json:"status"`
}

// Refund returns money from a payment.
type Refund struct {
	ID        string `json:"id"`
	PaymentID string `json:"payment_id"`
	Receipt   string `json:"receipt"`
	Amount    int64  `json:"amount"`
	Status    string `json:"status"`
}

// RefusedError means Razorpay understood the request and declined it, so
// sending it again unchanged will not help. Any other error leaves open
// whether the request took effect.
type RefusedError struct {
	// Reason is Razorpay's own words, for the operator's log.
	Reason string
}

func (e *RefusedError) Error() string { return "razorpay: refused: " + e.Reason }

// CreateOrder creates an order. The reference is shown in Razorpay's
// dashboard, to find the order by.
func (c *Client) CreateOrder(ctx context.Context, paise int64, reference string) (Order, error) {
	var o Order
	err := c.call(ctx, http.MethodPost, "/v1/orders", nil, map[string]any{
		"amount": paise, "currency": "INR", "receipt": reference, "notes": map[string]string{"twixt_top_up": reference},
	}, &o)
	if err == nil && (o.ID == "" || o.Amount != paise) {
		err = errors.New("razorpay: the order created is not the one asked for")
	}
	return o, err
}

// OrderPayments lists every attempt to pay an order.
func (c *Client) OrderPayments(ctx context.Context, orderID string) ([]Payment, error) {
	var list struct {
		Items []Payment `json:"items"`
	}
	err := c.call(ctx, http.MethodGet, "/v1/orders/"+url.PathEscape(orderID)+"/payments", nil, nil, &list)
	return list.Items, err
}

// Capture takes an authorized payment. Uncaptured, it goes back to the
// payer after a few days.
func (c *Client) Capture(ctx context.Context, paymentID string, paise int64) (Payment, error) {
	var p Payment
	err := c.call(ctx, http.MethodPost, "/v1/payments/"+url.PathEscape(paymentID)+"/capture", nil, map[string]any{"amount": paise, "currency": "INR"}, &p)
	return p, err
}

// CreateRefund returns part or all of a payment. Repeating it with the same
// reference returns the first refund and moves no more money.
func (c *Client) CreateRefund(ctx context.Context, paymentID string, paise int64, reference string) (Refund, error) {
	var r Refund
	err := c.call(ctx, http.MethodPost, "/v1/payments/"+url.PathEscape(paymentID)+"/refund",
		http.Header{"X-Refund-Idempotency": {reference}}, map[string]any{"amount": paise, "speed": "normal", "receipt": reference}, &r)
	return r, err
}

// GetRefund returns a refund as it is now.
func (c *Client) GetRefund(ctx context.Context, refundID string) (Refund, error) {
	var r Refund
	err := c.call(ctx, http.MethodGet, "/v1/refunds/"+url.PathEscape(refundID), nil, nil, &r)
	return r, err
}

// PaymentRefunds lists the refunds of a payment, up to the most the API
// returns at once.
func (c *Client) PaymentRefunds(ctx context.Context, paymentID string) ([]Refund, error) {
	var list struct {
		Items []Refund `json:"items"`
	}
	err := c.call(ctx, http.MethodGet, "/v1/payments/"+url.PathEscape(paymentID)+"/refunds?count=100", nil, nil, &list)
	return list.Items, err
}

func (c *Client) call(ctx context.Context, method, path string, header http.Header, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("razorpay: encode: %w", err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return fmt.Errorf("razorpay: request: %w", err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(c.keyID, c.keySecret)
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("razorpay: %w", err)
	}
	defer res.Body.Close() //nolint:errcheck // nothing to do if close fails
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponse))
	if err != nil {
		return fmt.Errorf("razorpay: read response: %w", err)
	}
	if res.StatusCode == http.StatusBadRequest {
		var e struct {
			Error struct {
				Description string `json:"description"`
			} `json:"error"`
		}
		_ = json.Unmarshal(raw, &e) // the status alone is enough
		return &RefusedError{Reason: e.Error.Description}
	}
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
		return fmt.Errorf("razorpay: unexpected status %d", res.StatusCode)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("razorpay: decode response: %w", err)
	}
	return nil
}

// Event is a webhook, reduced to what identifies its subject. Nothing else
// in it is used: it may be late, repeated or out of order, so the API is
// asked for the current state instead.
type Event struct {
	Type    string `json:"event"`
	Payload struct {
		Payment struct {
			Entity Payment `json:"entity"`
		} `json:"payment"`
		Order struct {
			Entity Order `json:"entity"`
		} `json:"order"`
		Refund struct {
			Entity Refund `json:"entity"`
		} `json:"refund"`
		Dispute struct {
			Entity struct {
				ID        string `json:"id"`
				PaymentID string `json:"payment_id"`
			} `json:"entity"`
		} `json:"dispute"`
	} `json:"payload"`
}

// ErrBadSignature means a webhook was not signed with the webhook secret.
var ErrBadSignature = errors.New("razorpay: webhook signature does not match")

// ParseEvent checks a webhook's signature over its exact bytes and reads it.
func ParseEvent(body []byte, signature, secret string) (Event, error) {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	got, err := hex.DecodeString(signature)
	if secret == "" || err != nil || !hmac.Equal(got, mac.Sum(nil)) {
		return Event{}, ErrBadSignature
	}
	var e Event
	if err := json.Unmarshal(body, &e); err != nil {
		return Event{}, fmt.Errorf("razorpay: decode webhook: %w", err)
	}
	return e, nil
}
