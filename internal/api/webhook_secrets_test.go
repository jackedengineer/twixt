package api_test

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackedengineer/twixt/internal/sealed"
	"github.com/jackedengineer/twixt/internal/webhook"
)

func (c *client) storedSecret(endpointID string) string {
	c.t.Helper()
	var stored string
	if err := c.pool.QueryRow(context.Background(), "SELECT secret FROM webhook_endpoints WHERE id = $1", endpointID).Scan(&stored); err != nil {
		c.t.Fatal(err)
	}
	return stored
}

// signedWith reports whether the receiver's latest delivery carries a
// valid signature for secret.
func (r *receiver) signedWith(t *testing.T, secret string) bool {
	t.Helper()
	got := r.got()
	if len(got) == 0 {
		t.Fatal("nothing was delivered")
	}
	req := got[len(got)-1]
	ts, err := strconv.ParseInt(req.header.Get("Webhook-Timestamp"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	want, err := webhook.Sign(secret, req.header.Get("Webhook-Id"), time.Unix(ts, 0), req.body)
	if err != nil {
		t.Fatal(err)
	}
	return req.header.Get("Webhook-Signature") == want
}

// A copy of the database must not be enough to forge deliveries: the
// signing secret is stored sealed, and still signs.
func TestSigningSecretsAreStoredSealed(t *testing.T) {
	c := newClient(t)
	rcv := newReceiver(t)
	id, secret := c.mustAddEndpoint(rcv.URL)

	stored := c.storedSecret(id)
	if !sealed.IsSealed(stored) || strings.Contains(stored, strings.TrimPrefix(secret, "whsec_")) {
		t.Fatalf("the secret is stored readable: %q", stored)
	}

	c.mustCreate(phoneOnly("+910000000001"))
	c.runWorker(local)
	if !rcv.signedWith(t, secret) {
		t.Fatal("the delivery is not signed with the secret the customer was given")
	}

	// A sealed secret moved to another endpoint's row does not open there,
	// so writing to the table cannot make one endpoint sign as another.
	rcv2 := newReceiver(t)
	id2, _ := c.mustAddEndpoint(rcv2.URL)
	c.exec("UPDATE webhook_endpoints SET secret = $1 WHERE id = $2", stored, id2)
	c.mustCreate(phoneOnly("+910000000002"))
	c.runWorker(local)
	if n := len(rcv2.got()); n != 0 {
		t.Fatalf("an endpoint holding another's sealed secret received %d deliveries", n)
	}

	// A worker with the wrong key sends nothing rather than something
	// signed wrongly.
	before := len(rcv.got())
	c.mustCreate(phoneOnly("+910000000003"))
	c.runWorker(webhook.Options{AllowPrivateTargets: true, Secrets: mustKeys("QkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkI=")})
	if n := len(rcv.got()); n != before {
		t.Fatalf("a worker without the key delivered %d times", n-before)
	}
}

// Secrets stored before sealing existed, and secrets sealed with a key
// being rotated out, are brought to the current key when a worker starts.
func TestOldSecretsAreResealed(t *testing.T) {
	c := newClient(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)

	rcv := newReceiver(t)
	id, secret := c.mustAddEndpoint(rcv.URL)
	// As a row written before sealing: the secret itself.
	c.exec("UPDATE webhook_endpoints SET secret = $1 WHERE id = $2", secret, id)

	c.mustCreate(phoneOnly("+910000000001"))
	c.runWorker(local)
	if !rcv.signedWith(t, secret) {
		t.Fatal("a secret stored as plain text no longer signs")
	}

	if _, err := webhook.NewWorker(c.pool, log, local).SealSecrets(ctx); err != nil {
		t.Fatal(err)
	}
	afterSeal := c.storedSecret(id)
	if !testKeys.Current(afterSeal) {
		t.Fatalf("plain text was not sealed: %q", afterSeal)
	}

	// Rotation: a new key listed first, the old one still listed.
	rotated := mustKeys("Q0NDQ0NDQ0NDQ0NDQ0NDQ0NDQ0NDQ0NDQ0NDQ0NDQ0M=,QUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUE=")
	opts := webhook.Options{AllowPrivateTargets: true, Secrets: rotated}
	if _, err := webhook.NewWorker(c.pool, log, opts).SealSecrets(ctx); err != nil {
		t.Fatal(err)
	}
	afterRotation := c.storedSecret(id)
	if !rotated.Current(afterRotation) || afterRotation == afterSeal {
		t.Fatal("the secret was not re-sealed with the new key")
	}
	n, err := webhook.NewWorker(c.pool, log, opts).SealSecrets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if c.storedSecret(id) != afterRotation {
		t.Fatalf("a second pass changed a secret that was already current (%d replaced)", n)
	}

	c.mustCreate(phoneOnly("+910000000002"))
	c.runWorker(opts)
	if !rcv.signedWith(t, secret) {
		t.Fatal("after rotation the delivery is not signed with the customer's secret")
	}
}
