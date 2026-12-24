package api_test

import (
	"net/http"
	"testing"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/email"
)

func (c *client) activity(query string) reply {
	return c.do(http.MethodGet, "/v1/balance/transactions"+query, nil)
}

func TestWalletActivityListsTopUpsAndCharges(t *testing.T) {
	c := liveClient(t, 1)
	c.activity("").want(t, http.StatusOK, "object", "list", "has_more", false,
		"data.0.object", "balance_transaction", "data.0.type", "top_up", "data.0.amount.amount", "1.00", "data.0.amount.currency", "INR")

	// A hold is not activity: nothing has left the wallet for good.
	sent := c.send(welcome(nil)).body["id"].(string)
	if n := len(c.activity("").body["data"].([]any)); n != 1 {
		t.Fatalf("%d transactions while an email is only queued, want 1", n)
	}
	c.deliver(&provider{})
	c.activity("").want(t, http.StatusOK, "data.0.type", "charge", "data.0.amount.amount", "0.05", "data.0.reference", sent, "data.1.type", "top_up")

	// Nor is a hold that was returned.
	c.send(welcome(nil))
	c.deliver(&provider{err: &email.RejectedError{Reason: email.ReasonRejected}})
	if n := len(c.activity("").body["data"].([]any)); n != 2 {
		t.Fatalf("%d transactions after a refunded email, want 2", n)
	}

	// A verification code is charged the same way.
	v := c.create(emailTo(someone()))
	c.sendCodes(&provider{})
	c.activity("").want(t, http.StatusOK, "data.0.type", "charge", "data.0.amount.amount", "0.04", "data.0.reference", attemptID(v, 0))

	// What is listed accounts for the balance exactly.
	c.wantBalance("0.91", "0.00", "0.09")
}

func TestWalletActivityIsPagedAndPrivate(t *testing.T) {
	c := liveClient(t, 1)
	c.topUp(2_000_000)
	c.topUp(3_000_000)
	page := c.activity("?limit=2")
	page.want(t, http.StatusOK, "has_more", true, "data.0.amount.amount", "3.00", "data.1.amount.amount", "2.00")
	c.activity("?limit=2&starting_after="+at(page.body, "data", 1, "id").(string)).want(t, http.StatusOK, "has_more", false, "data.0.amount.amount", "1.00")
	c.activity("?limit=0").want(t, http.StatusBadRequest, "error.param", "limit")
	c.activity("?starting_after=ltxn_nope").want(t, http.StatusBadRequest, "error.param", "starting_after")

	// The wallet is the project's: a test key for the same project sees it.
	// Another project sees nothing, and cannot page from this one's ids.
	other := c.another(apikey.Live)
	if n := len(other.activity("").body["data"].([]any)); n != 0 {
		t.Fatalf("another project lists %d of this project's transactions", n)
	}
	other.activity("?starting_after="+at(page.body, "data", 0, "id").(string)).want(t, http.StatusBadRequest, "error.param", "starting_after")
}
