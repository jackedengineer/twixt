package api_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/billing"
	"github.com/jackedengineer/twixt/internal/email"
	"github.com/jackedengineer/twixt/internal/guard"
	"github.com/jackedengineer/twixt/internal/ledger"
)

// testRules are small enough to break with a handful of messages. A code
// counts at once, with no time allowed for entering it.
var testRules = guard.Rules{
	Window: time.Hour, MinBounces: 3, BouncePercent: 50, MinComplaints: 2, ComplaintPercent: 50,
	CodesWindow: time.Hour, MinCodes: 4, UsedPercent: 50,
}

// checkSending runs the sending checks over every project in the database.
func (c *client) checkSending() {
	c.t.Helper()
	g := guard.New(c.pool, slog.New(slog.NewTextHandler(io.Discard, nil)), testRules)
	if _, err := g.RunOnce(context.Background()); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) wantSuspended(reason string) {
	c.t.Helper()
	c.do(http.MethodGet, "/v1/balance", nil).want(c.t, http.StatusOK, "live", false, "suspension.reason", reason)
	c.create(emailTo(someone())).want(c.t, http.StatusForbidden, "error.code", "project_suspended")
	c.wantAnnounced(c.proj.id, "project.suspended")
}

func (c *client) wantLive() {
	c.t.Helper()
	c.do(http.MethodGet, "/v1/balance", nil).want(c.t, http.StatusOK, "live", true, "suspension", nil)
}

// useCode sends a code and enters it, as a real sign-in does.
func (c *client) useCode() (attID, addr string) {
	c.t.Helper()
	addr = someone()
	verID, attID, code := c.sentCode(addr)
	c.check(verID, code).want(c.t, http.StatusOK, "valid", true)
	return attID, addr
}

func funded(c *client) *client {
	c.topUp(5 * ledger.MicrosPerRupee)
	return c
}

func TestAProjectWhoseCodesBounceIsSuspended(t *testing.T) {
	bad := liveClient(t, 5)
	good := funded(bad.another(apikey.Live))
	for i := range 4 {
		att, addr := bad.useCode()
		if i < 3 {
			bad.mustReport(bounced(att, addr, true))
		}
		att, addr = good.useCode()
		if i == 0 {
			good.mustReport(bounced(att, addr, true)) // one typo is not a pattern
		}
		if i == 1 {
			good.mustReport(bounced(att, addr, false)) // nor is a full mailbox
		}
	}
	bad.checkSending()
	bad.wantSuspended("bounces")
	good.wantLive()
	if n := len(good.announced(bad.proj.id)); n != 0 {
		t.Fatalf("another project sees %d of the events", n)
	}

	// Checking again does not suspend, or announce, twice.
	bad.checkSending()
	bad.wantAnnounced(bad.proj.id, "project.suspended")

	// Once resumed it is judged on what it sends from then on.
	if did, err := billing.Resume(context.Background(), bad.pool, bad.proj.id); err != nil || !did {
		t.Fatalf("resume: did = %v, err = %v", did, err)
	}
	bad.checkSending()
	bad.wantLive()
}

func TestAProjectWhoseCodesAreMarkedAsSpamIsSuspended(t *testing.T) {
	c := liveClient(t, 5)
	for range 2 {
		att, addr := c.useCode()
		c.mustReport(email.Report{EmailID: att, Type: email.EventComplained, Recipients: to(addr)})
	}
	c.useCode()
	c.checkSending()
	c.wantSuspended("complaints")
}

// Codes nobody enters are codes nobody asked for: a sign-up form being
// used to fill strangers' inboxes.
func TestAProjectWhoseCodesNobodyEntersIsSuspended(t *testing.T) {
	bad := liveClient(t, 5)
	good := funded(bad.another(apikey.Live))
	for i := range 4 {
		bad.sentCode(someone())
		if i < 2 {
			good.useCode()
		} else {
			good.sentCode(someone())
		}
	}
	bad.checkSending()
	bad.wantSuspended("unused_codes")
	good.wantLive()
}

func TestAProjectWhoseEmailsBounceIsSuspended(t *testing.T) {
	bad := liveClient(t, 5)
	for i := range 4 {
		addr := someone()
		id := bad.sentEmail(addr)
		if i < 3 {
			bad.mustReport(email.Report{EmailID: id, Type: email.EventBounced, Permanent: true, BounceReason: email.BounceMailboxNotFound, Recipients: to(addr)})
		}
	}
	// A full mailbox is the receiving server's trouble, not the sender's.
	good := liveClient(t, 5)
	for range 4 {
		addr := someone()
		good.mustReport(email.Report{EmailID: good.sentEmail(addr), Type: email.EventBounced, BounceReason: email.BounceMailboxFull, Recipients: to(addr)})
	}
	bad.checkSending()
	bad.wantSuspended("bounces")
	good.wantLive()
}
