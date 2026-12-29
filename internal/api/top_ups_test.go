package api_test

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
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/ledger"
	"github.com/jackedengineer/twixt/internal/payment"
	"github.com/jackedengineer/twixt/internal/razorpay"
)

// gateway stands in for Razorpay: it keeps orders, payments and refunds,
// and can be told to misbehave.
type gateway struct {
	mu       sync.Mutex
	orders   map[string]int64
	payments map[string][]*razorpay.Payment // by order
	refunds  []*razorpay.Refund
	captures int
	// down answers every call with a 502. loseRefund carries out the next
	// refund but loses the answer. refuseRefund declines refunds. forgetful
	// stops it recognising a repeated refund.
	down, loseRefund, refuseRefund, forgetful bool
	refundStatus                              string
}

// withRazorpay gives the next test server a payment provider.
func withRazorpay(t *testing.T) *gateway {
	t.Helper()
	g := &gateway{orders: map[string]int64{}, payments: map[string][]*razorpay.Payment{}, refundStatus: "processed"}
	srv := httptest.NewServer(g)
	payments = razorpay.New("rzp_test_key", "key-secret", srv.URL)
	t.Cleanup(func() { srv.Close(); payments = nil })
	return g
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	answer := func(status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	refuse := func(why string) {
		answer(http.StatusBadRequest, obj{"error": obj{"code": "BAD_REQUEST_ERROR", "description": why}})
	}
	if user, pass, _ := r.BasicAuth(); user != "rzp_test_key" || pass != "key-secret" {
		answer(http.StatusUnauthorized, obj{})
		return
	}
	if g.down {
		answer(http.StatusBadGateway, obj{})
		return
	}
	var in struct {
		Amount            int64
		Currency, Receipt string
	}
	if r.Method == http.MethodPost {
		_ = json.NewDecoder(r.Body).Decode(&in)
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/"), "/")
	switch {
	case r.Method == http.MethodPost && parts[0] == "orders":
		o := id.New("order")
		g.orders[o] = in.Amount
		answer(http.StatusOK, obj{"id": o, "amount": in.Amount, "currency": in.Currency, "receipt": in.Receipt, "status": "created"})
	case parts[0] == "orders":
		list := g.payments[parts[1]]
		if list == nil {
			list = []*razorpay.Payment{}
		}
		answer(http.StatusOK, obj{"entity": "collection", "count": len(list), "items": list})
	case len(parts) == 3 && parts[2] == "capture":
		p := g.payment(parts[1])
		if p.Status != "authorized" {
			refuse("This payment has already been captured")
			return
		}
		p.Status = "captured"
		g.captures++
		answer(http.StatusOK, p)
	case len(parts) == 3 && parts[2] == "refund":
		key := r.Header.Get("X-Refund-Idempotency")
		for _, f := range g.refunds {
			if f.Receipt == key && !g.forgetful {
				answer(http.StatusOK, f)
				return
			}
		}
		if g.refuseRefund {
			refuse("Your account does not have enough balance")
			return
		}
		f := &razorpay.Refund{ID: id.New("rfnd"), PaymentID: parts[1], Receipt: in.Receipt, Amount: in.Amount, Status: g.refundStatus}
		g.refunds = append(g.refunds, f)
		g.payment(parts[1]).AmountRefunded += in.Amount
		if g.loseRefund {
			g.loseRefund = false
			answer(http.StatusBadGateway, obj{})
			return
		}
		answer(http.StatusOK, f)
	case len(parts) == 3 && parts[2] == "refunds":
		answer(http.StatusOK, obj{"items": g.refunds})
	case parts[0] == "refunds":
		for _, f := range g.refunds {
			if f.ID == parts[1] {
				answer(http.StatusOK, f)
				return
			}
		}
		refuse("no such refund")
	default:
		answer(http.StatusNotFound, obj{})
	}
}

func (g *gateway) payment(paymentID string) *razorpay.Payment {
	for _, list := range g.payments {
		for _, p := range list {
			if p.ID == paymentID {
				return p
			}
		}
	}
	return &razorpay.Payment{}
}

// pay records a payment for an order and returns its id. change adjusts it.
func (g *gateway) pay(orderID string, change func(*razorpay.Payment)) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	p := &razorpay.Payment{ID: id.New("pay"), OrderID: orderID, Amount: g.orders[orderID], Currency: "INR", Status: "captured"}
	if change != nil {
		change(p)
	}
	g.payments[orderID] = append(g.payments[orderID], p)
	return p.ID
}

func (g *gateway) set(change func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	change()
}

// payer is a signed-in person with an approved project.
func payer(t *testing.T, c *client) *browser {
	t.Helper()
	b := signIn(t, c)
	b.sql("UPDATE projects SET live_enabled_at = now() WHERE id = $1", b.project)
	return b
}

func (b *browser) startTopUp(rupees string) (topUpID, orderID string) {
	b.t.Helper()
	r := b.do(http.MethodPost, b.in("live", "/top_ups"), obj{"amount": rupees})
	r.want(b.t, http.StatusCreated, "object", "top_up", "status", "created", "checkout.key_id", "rzp_test_key", "checkout.currency", "INR")
	return r.body["id"].(string), at(r.body, "checkout", "order_id").(string)
}

func (b *browser) checkTopUp(topUpID, status string) {
	b.t.Helper()
	b.do(http.MethodPost, b.in("live", "/top_ups/"+topUpID+"/check"), nil).want(b.t, http.StatusOK, "id", topUpID, "status", status)
}

func (b *browser) wantAvailable(amount string) {
	b.t.Helper()
	b.do(http.MethodGet, b.in("live", "/balance"), nil).want(b.t, http.StatusOK, "available.amount", amount)
}

func (c *client) paymentService() *payment.Service {
	return payment.New(c.pool, payments, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// work runs the payment worker once over whatever is due for one project;
// other tests' leftovers are pushed out of the way.
func (b *browser) work() error {
	b.t.Helper()
	b.sql("UPDATE top_ups SET next_check_at = next_check_at + interval '1 year' WHERE project_id <> $1 AND next_check_at IS NOT NULL", b.project)
	b.sql("UPDATE top_up_refunds SET next_check_at = next_check_at + interval '1 year' WHERE project_id <> $1 AND next_check_at IS NOT NULL", b.project)
	_, err := b.paymentService().RunOnce(context.Background())
	return err
}

// allDue makes the project's top-ups and refunds due now.
func (b *browser) allDue() {
	b.t.Helper()
	b.sql("UPDATE top_ups SET next_check_at = now() WHERE project_id = $1 AND next_check_at IS NOT NULL", b.project)
	b.sql("UPDATE top_up_refunds SET next_check_at = now() WHERE project_id = $1 AND next_check_at IS NOT NULL", b.project)
}

// notify sends a webhook as Razorpay does, signed with secret.
func (c *client) notify(event obj, secret string) reply {
	c.t.Helper()
	body, err := json.Marshal(event)
	if err != nil {
		c.t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	req, _ := http.NewRequest(http.MethodPost, c.srv.URL+"/webhooks/razorpay", bytes.NewReader(body))
	req.Header.Set("X-Razorpay-Signature", hex.EncodeToString(mac.Sum(nil)))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // test cleanup
	raw, _ := io.ReadAll(res.Body)
	r := reply{status: res.StatusCode, raw: string(raw)}
	_ = json.Unmarshal(raw, &r.body)
	return r
}

func about(event, kind string, entity obj) obj {
	return obj{"entity": "event", "event": event, "payload": obj{kind: obj{"entity": entity}}}
}

func TestMoneyIsAddedOnlyOnceItIsPaid(t *testing.T) {
	g := withRazorpay(t)
	b := payer(t, newClient(t))
	b.do(http.MethodGet, b.in("live", "/top_ups/options"), nil).want(t, http.StatusOK, "available", true, "minimum.amount", "100.00", "maximum.amount", "10000.00")

	topUp, order := b.startTopUp("500")
	if g.orders[order] != 50_000 {
		t.Fatalf("order for %d paise, want 50000", g.orders[order])
	}
	// The browser says it paid. The provider does not.
	b.checkTopUp(topUp, "created")
	g.pay(order, func(p *razorpay.Payment) { p.Status = "failed" })
	b.checkTopUp(topUp, "created")
	b.wantAvailable("0.00")

	g.pay(order, nil)
	b.checkTopUp(topUp, "paid")
	b.checkTopUp(topUp, "paid")
	b.wantAvailable("500.00")
	b.do(http.MethodGet, b.in("live", "/balance/transactions"), nil).want(t, http.StatusOK, "data.0.type", "top_up", "data.0.amount.amount", "500.00", "data.0.reference", topUp, "has_more", false)
	r := b.do(http.MethodGet, b.in("live", "/events"), nil)
	if typesOf(r) != "balance.topped_up" {
		t.Fatalf("events = %s", r.raw)
	}
	r.want(t, http.StatusOK, "data.0.data.object", "balance_transaction", "data.0.data.amount.amount", "500.00")
}

func TestEveryRouteToAPaymentCreditsItOnce(t *testing.T) {
	g := withRazorpay(t)
	b := payer(t, newClient(t))
	topUp, order := b.startTopUp("250.50")
	pay := g.pay(order, nil)
	b.allDue()
	svc := b.paymentService()

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { _, _ = svc.Check(context.Background(), b.project, topUp) })
		wg.Go(func() { _, _ = svc.RunOnce(context.Background()) })
		wg.Go(func() {
			b.notify(about("payment.captured", "payment", obj{"id": pay, "order_id": order}), paymentWebhookSecret)
		})
	}
	wg.Wait()
	b.checkTopUp(topUp, "paid")
	b.wantAvailable("250.50")
	if r := b.do(http.MethodGet, b.in("live", "/events"), nil); typesOf(r) != "balance.topped_up" {
		t.Fatalf("events = %s", r.raw)
	}
}

func TestAPaymentIsFoundWithoutTheBrowser(t *testing.T) {
	g := withRazorpay(t)
	b := payer(t, newClient(t))

	// By webhook: the worker looks at once.
	_, order := b.startTopUp("100")
	pay := g.pay(order, nil)
	if err := b.work(); err != nil {
		t.Fatal(err)
	}
	b.wantAvailable("0.00") // not due yet
	b.notify(about("payment.captured", "payment", obj{"id": pay, "order_id": order}), paymentWebhookSecret).want(t, http.StatusOK)
	if err := b.work(); err != nil {
		t.Fatal(err)
	}
	b.wantAvailable("100.00")

	// With no webhook either, after an outage: when the next check is due.
	_, order = b.startTopUp("200")
	g.pay(order, nil)
	b.allDue()
	g.set(func() { g.down = true })
	if err := b.work(); err == nil {
		t.Fatal("the worker hid that the provider was down")
	}
	b.wantAvailable("100.00")
	g.set(func() { g.down = false })
	b.allDue()
	if err := b.work(); err != nil {
		t.Fatal(err)
	}
	b.wantAvailable("300.00")
}

func TestAnUnpaidTopUpExpiresButALatePaymentStillCounts(t *testing.T) {
	g := withRazorpay(t)
	b := payer(t, newClient(t))
	topUp, order := b.startTopUp("100")
	b.sql("UPDATE top_ups SET created_at = now() - interval '4 days' WHERE id = $1", topUp)
	b.allDue()
	if err := b.work(); err != nil {
		t.Fatal(err)
	}
	b.checkTopUp(topUp, "expired")
	b.notify(about("order.paid", "order", obj{"id": order}), paymentWebhookSecret).want(t, http.StatusOK)
	g.pay(order, nil)
	if err := b.work(); err != nil {
		t.Fatal(err)
	}
	b.checkTopUp(topUp, "paid")
	b.wantAvailable("100.00")
}

func TestAnAuthorizedPaymentIsCaptured(t *testing.T) {
	g := withRazorpay(t)
	b := payer(t, newClient(t))
	topUp, order := b.startTopUp("100")
	g.pay(order, func(p *razorpay.Payment) { p.Status = "authorized" })
	b.checkTopUp(topUp, "paid")
	b.wantAvailable("100.00")
	if g.captures != 1 {
		t.Fatalf("captures = %d, want 1", g.captures)
	}
}

func TestAPaymentThatDoesNotMatchIsNotCredited(t *testing.T) {
	for name, change := range map[string]func(*razorpay.Payment){
		"less than asked":    func(p *razorpay.Payment) { p.Amount = 100 },
		"another currency":   func(p *razorpay.Payment) { p.Currency = "USD" },
		"another order":      func(p *razorpay.Payment) { p.OrderID = "order_other" },
		"already refunded":   func(p *razorpay.Payment) { p.Status, p.AmountRefunded = "refunded", p.Amount },
		"partially refunded": func(p *razorpay.Payment) { p.AmountRefunded = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			g := withRazorpay(t)
			b := payer(t, newClient(t))
			topUp, order := b.startTopUp("100")
			g.pay(order, change)
			b.checkTopUp(topUp, "created")
			b.wantAvailable("0.00")
		})
	}
}

func TestStartingATopUpIsRefusedClearly(t *testing.T) {
	g := withRazorpay(t)
	b := payer(t, newClient(t))
	path := b.in("live", "/top_ups")
	for _, amount := range []string{"", "99.99", "10000.01", "-500", "500.001", "1e3", "five hundred"} {
		b.do(http.MethodPost, path, obj{"amount": amount}).want(t, http.StatusBadRequest, "error.code", "parameter_invalid", "error.param", "amount")
	}
	g.set(func() { g.down = true })
	b.do(http.MethodPost, path, obj{"amount": "100"}).want(t, http.StatusBadGateway, "error.code", "payment_provider_unavailable")
	g.set(func() { g.down = false })

	for range 20 {
		b.startTopUp("100")
	}
	b.do(http.MethodPost, path, obj{"amount": "100"}).want(t, http.StatusTooManyRequests, "error.code", "top_up_limit_reached")

	b.sql("UPDATE projects SET live_enabled_at = NULL WHERE id = $1", b.project)
	b.do(http.MethodPost, path, obj{"amount": "100"}).want(t, http.StatusForbidden, "error.code", "project_not_live")

	payments = nil
	off := payer(t, newClient(t))
	off.do(http.MethodGet, off.in("live", "/top_ups/options"), nil).want(t, http.StatusOK, "available", false)
	off.do(http.MethodPost, off.in("live", "/top_ups"), obj{"amount": "100"}).want(t, http.StatusForbidden, "error.code", "top_ups_unavailable")
}

func TestATopUpBelongsToItsProject(t *testing.T) {
	g := withRazorpay(t)
	c := newClient(t)
	a, b := payer(t, c), payer(t, c)
	topUp, order := a.startTopUp("100")
	g.pay(order, nil)
	b.do(http.MethodPost, b.in("live", "/top_ups/"+topUp+"/check"), nil).want(t, http.StatusNotFound, "error.code", "top_up_not_found")
	b.do(http.MethodPost, "/projects/"+a.project+"/live/top_ups/"+topUp+"/check", nil).want(t, http.StatusNotFound, "error.code", "project_not_found")
	b.do(http.MethodPost, "/projects/"+a.project+"/live/top_ups", obj{"amount": "100"}).want(t, http.StatusNotFound, "error.code", "project_not_found")
	a.checkTopUp(topUp, "paid")
	a.wantAvailable("100.00")
	b.wantAvailable("0.00")
	// An API key cannot start one.
	c.another(apikey.Live).do(http.MethodPost, "/v1/top_ups", obj{"amount": "100"}).want(t, http.StatusNotFound)
}

func TestPaymentWebhooksAreAuthenticated(t *testing.T) {
	g := withRazorpay(t)
	b := payer(t, newClient(t))
	_, order := b.startTopUp("100")
	g.pay(order, nil)
	event := about("payment.captured", "payment", obj{"id": "pay_x", "order_id": order})
	for _, secret := range []string{"", "wrong"} {
		b.notify(event, secret).want(t, http.StatusBadRequest, "error.code", "invalid_signature")
	}
	if err := b.work(); err != nil {
		t.Fatal(err)
	}
	b.wantAvailable("0.00") // a forged notice does not even prompt a look

	// Another application's events on a shared account are not ours to refuse.
	for _, e := range []obj{
		about("payment.captured", "payment", obj{"id": "pay_other", "order_id": "order_other"}),
		about("refund.processed", "refund", obj{"id": "rfnd_other", "payment_id": "pay_other", "receipt": nil}),
		about("payment.dispute.created", "dispute", obj{"id": "disp_other", "payment_id": "pay_other"}),
		about("subscription.charged", "subscription", obj{"id": "sub_other"}),
	} {
		b.notify(e, paymentWebhookSecret).want(t, http.StatusOK, "status", "ok")
	}
	b.do(http.MethodGet, b.in("live", "/balance"), nil).want(t, http.StatusOK, "live", true)
}

// paidTopUp adds money and returns the top-up and payment ids.
func (b *browser) paidTopUp(g *gateway, rupees string) (topUpID, paymentID string) {
	b.t.Helper()
	topUpID, order := b.startTopUp(rupees)
	paymentID = g.pay(order, nil)
	b.checkTopUp(topUpID, "paid")
	return topUpID, paymentID
}

func (b *browser) refund(topUpID string, rupees int64) error {
	_, err := b.paymentService().Refund(context.Background(), topUpID, rupees*ledger.MicrosPerRupee)
	return err
}

func TestARefundLeavesTheWalletAtOnce(t *testing.T) {
	g := withRazorpay(t)
	b := payer(t, newClient(t))
	topUp, _ := b.paidTopUp(g, "500")
	if err := b.refund(topUp, 200); err != nil {
		t.Fatal(err)
	}
	b.wantAvailable("300.00")
	for range 3 {
		b.allDue()
		if err := b.work(); err != nil {
			t.Fatal(err)
		}
	}
	if len(g.refunds) != 1 || g.refunds[0].Amount != 20_000 {
		t.Fatalf("refunds = %+v", g.refunds)
	}
	b.wantAvailable("300.00")
	b.do(http.MethodGet, b.in("live", "/balance/transactions"), nil).want(t, http.StatusOK, "data.0.type", "refund", "data.0.amount.amount", "200.00")

	// No more can go back than came in, or than is left.
	if err := b.refund(topUp, 301); !errors.Is(err, payment.ErrAmount) {
		t.Fatalf("over-refund: %v", err)
	}
	b.sql("UPDATE projects SET live_enabled_at = now() WHERE id = $1", b.project)
	other, _ := b.paidTopUp(g, "100")
	if err := b.refund(topUp, 300); err != nil {
		t.Fatal(err)
	}
	if err := b.refund(other, 100); err != nil {
		t.Fatal(err)
	}
	b.wantAvailable("0.00")
	unpaid, _ := b.startTopUp("100")
	if err := b.refund(unpaid, 100); !errors.Is(err, payment.ErrNotPaid) {
		t.Fatalf("refund of an unpaid top-up: %v", err)
	}
}

func TestMoneyAlreadySpentCannotBeRefunded(t *testing.T) {
	g := withRazorpay(t)
	b := payer(t, newClient(t))
	topUp, _ := b.paidTopUp(g, "100")
	tx, err := b.pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := ledger.Reserve(context.Background(), tx, b.project, ledger.MicrosPerRupee, id.New("em")); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := b.refund(topUp, 100); !errors.Is(err, ledger.ErrInsufficientFunds) {
		t.Fatalf("err = %v", err)
	}
	b.wantAvailable("99.00")
	if err := b.work(); err != nil || len(g.refunds) != 0 {
		t.Fatalf("refunds = %+v, err = %v", g.refunds, err)
	}
}

func TestARefundWithALostAnswerIsNotRepeated(t *testing.T) {
	// The second time the provider refuses, because the money has already
	// gone back. That must not put it back in the wallet as well.
	for _, forgetful := range []bool{false, true} {
		t.Run(fmt.Sprintf("forgetful=%v", forgetful), func(t *testing.T) { lostRefundAnswer(t, forgetful) })
	}
}

func lostRefundAnswer(t *testing.T, forgetful bool) {
	g := withRazorpay(t)
	b := payer(t, newClient(t))
	topUp, _ := b.paidTopUp(g, "100")
	if err := b.refund(topUp, 100); err != nil {
		t.Fatal(err)
	}
	g.set(func() { g.loseRefund, g.forgetful = true, forgetful })
	if err := b.work(); err == nil {
		t.Fatal("the lost answer was not reported")
	}
	g.set(func() { g.refuseRefund = forgetful })
	b.allDue()
	if err := b.work(); err != nil {
		t.Fatal(err)
	}
	if len(g.refunds) != 1 {
		t.Fatalf("%d refunds, want 1", len(g.refunds))
	}
	b.wantAvailable("0.00")
}

func TestARefusedRefundComesBackToTheWallet(t *testing.T) {
	for name, set := range map[string]func(*gateway){
		"refused at once": func(g *gateway) { g.refuseRefund = true },
		"failed later":    func(g *gateway) { g.refundStatus = "pending" },
	} {
		t.Run(name, func(t *testing.T) {
			g := withRazorpay(t)
			b := payer(t, newClient(t))
			topUp, _ := b.paidTopUp(g, "100")
			g.set(func() { set(g) })
			if err := b.refund(topUp, 100); err != nil {
				t.Fatal(err)
			}
			if err := b.work(); err != nil {
				t.Fatal(err)
			}
			g.set(func() {
				for _, f := range g.refunds {
					f.Status = "failed"
				}
			})
			for _, f := range g.refunds {
				b.notify(about("refund.failed", "refund", obj{"id": f.ID, "payment_id": f.PaymentID, "receipt": f.Receipt}), paymentWebhookSecret).want(t, http.StatusOK)
			}
			for range 2 {
				if err := b.work(); err != nil {
					t.Fatal(err)
				}
			}
			b.do(http.MethodGet, b.in("live", "/balance"), nil).want(t, http.StatusOK, "available.amount", "100.00", "live", true)
			b.do(http.MethodGet, b.in("live", "/balance/transactions"), nil).want(t, http.StatusOK, "data.0.type", "refund_reversal", "data.1.type", "refund")
			if got := typesOf(b.do(http.MethodGet, b.in("live", "/events"), nil)); !strings.Contains(got, "balance.refund_reversed") {
				t.Fatalf("events = %s", got)
			}
		})
	}
}

func TestMoneyTakenBackStopsLiveSending(t *testing.T) {
	for name, event := range map[string]func(pay string) obj{
		"dispute": func(pay string) obj {
			return about("payment.dispute.created", "dispute", obj{"id": "disp_1", "payment_id": pay})
		},
		"refund made elsewhere": func(pay string) obj {
			return about("refund.processed", "refund", obj{"id": "rfnd_1", "payment_id": pay, "receipt": nil})
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := withRazorpay(t)
			b := payer(t, newClient(t))
			_, pay := b.paidTopUp(g, "100")
			b.notify(event(pay), paymentWebhookSecret).want(t, http.StatusOK)
			b.do(http.MethodGet, b.in("live", "/balance"), nil).want(t, http.StatusOK, "live", false, "available.amount", "100.00")
		})
	}
	// A refund of our own does not.
	g := withRazorpay(t)
	b := payer(t, newClient(t))
	topUp, pay := b.paidTopUp(g, "100")
	if err := b.refund(topUp, 50); err != nil {
		t.Fatal(err)
	}
	if err := b.work(); err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{"refund.created", "refund.processed"} {
		for _, receipt := range []any{g.refunds[0].Receipt, nil} {
			b.notify(about(event, "refund", obj{"id": g.refunds[0].ID, "payment_id": pay, "receipt": receipt}), paymentWebhookSecret).want(t, http.StatusOK)
		}
	}
	b.do(http.MethodGet, b.in("live", "/balance"), nil).want(t, http.StatusOK, "live", true, "available.amount", "50.00")
}
