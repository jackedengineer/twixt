package api_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jackedengineer/twixt/internal/verify"
)

// from asks for a code for a new recipient, as one end user at ip.
func (c *client) from(ip string) reply {
	return c.create(obj{"to": obj{"email": someone()}, "ip_address": ip})
}

func (c *client) fill(ip string) {
	c.t.Helper()
	for i := range verify.MaxVerificationsPerIPPerHour {
		if r := c.from(ip); r.status != http.StatusCreated {
			c.t.Fatalf("verification %d from %s: status %d: %s", i+1, ip, r.status, r.raw)
		}
	}
}

func TestOneAddressCanStartOnlySoManyVerifications(t *testing.T) {
	c := newClient(t)
	c.fill("203.0.113.24")

	over := c.from("203.0.113.24")
	over.want(t, http.StatusTooManyRequests, "error.type", "rate_limit_error", "error.code", "ip_rate_limited")
	// The refusal stored nothing.
	if n := c.rows("SELECT count(*) FROM verifications WHERE project_id = $1", c.proj.id); n != verify.MaxVerificationsPerIPPerHour {
		t.Fatalf("%d verifications stored, want %d", n, verify.MaxVerificationsPerIPPerHour)
	}

	// Another address, and a request with no address, are unaffected.
	c.from("203.0.113.25").want(t, http.StatusCreated)
	c.create(obj{"to": obj{"email": someone()}}).want(t, http.StatusCreated)

	// Asking again for a recipient who is still waiting is not a new
	// verification, so the refused address can still do that.
	waiting := someone()
	c.create(obj{"to": obj{"email": waiting}}).want(t, http.StatusCreated)
	c.create(obj{"to": obj{"email": waiting}, "ip_address": "203.0.113.24"}).want(t, http.StatusOK)

	// The count is of the last hour.
	c.exec("UPDATE verifications SET created_at = created_at - interval '61 minutes' WHERE project_id = $1", c.proj.id)
	c.from("203.0.113.24").want(t, http.StatusCreated)
}

func TestTheAddressLimitIsPerProject(t *testing.T) {
	c := newClient(t)
	c.fill("203.0.113.30")
	c.from("203.0.113.30").want(t, http.StatusTooManyRequests, "error.code", "ip_rate_limited")
	// A second tenant's users at the same address are not refused, and
	// nothing ties the two projects' records of that address together.
	other := c.another(c.proj.key.Mode)
	other.from("203.0.113.30").want(t, http.StatusCreated)
	if n := c.rows(`SELECT count(*) FROM verifications a JOIN verifications b ON a.ip_key = b.ip_key
		WHERE a.project_id = $1 AND b.project_id = $2`, c.proj.id, other.proj.id); n != 0 {
		t.Fatal("two projects store the same key for one address")
	}
}

func TestIPv6IsCountedByItsBlock(t *testing.T) {
	c := newClient(t)
	// One subscriber can use any address in their /64.
	for i := range verify.MaxVerificationsPerIPPerHour {
		c.from("2001:db8:1:2::"+strings.Repeat("a", i%4+1)).want(t, http.StatusCreated)
	}
	c.from("2001:db8:1:2:ffff::1").want(t, http.StatusTooManyRequests, "error.code", "ip_rate_limited")
	c.from("2001:db8:1:3::1").want(t, http.StatusCreated)
}

func TestAnAddressThatIdentifiesNobodyIsNotCounted(t *testing.T) {
	c := newClient(t)
	// A customer who sends their proxy's address must not lock every user
	// out after thirty sign-ups.
	for _, ip := range []string{"10.0.0.5", "127.0.0.1", "::1", "192.168.1.10"} {
		for range verify.MaxVerificationsPerIPPerHour/4 + 2 {
			c.from(ip).want(t, http.StatusCreated)
		}
	}
	if n := c.rows("SELECT count(*) FROM verifications WHERE project_id = $1 AND ip_key IS NOT NULL", c.proj.id); n != 0 {
		t.Fatalf("%d private addresses were recorded", n)
	}
}

func TestTheAddressIsValidatedAndNeverStoredOrReturned(t *testing.T) {
	c := newClient(t)
	for _, bad := range []string{"not-an-address", "203.0.113.24:443", "203.0.113", "203.0.113.24/32"} {
		c.from(bad).want(t, http.StatusBadRequest, "error.code", "parameter_invalid", "error.param", "ip_address")
	}
	r := c.from("203.0.113.77")
	r.want(t, http.StatusCreated)
	if strings.Contains(r.raw, "203.0.113.77") || strings.Contains(c.do(http.MethodGet, "/v1/events", nil).raw, "203.0.113.77") {
		t.Fatal("the end user's address is returned by the API")
	}
	var found bool
	if err := c.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM verifications v WHERE v.project_id = $1 AND to_jsonb(v)::text LIKE '%203.0.113.77%')
		OR EXISTS (SELECT 1 FROM events e WHERE e.project_id = $1 AND e::text LIKE '%203.0.113.77%')`, c.proj.id).Scan(&found); err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatal("the end user's address is stored in the clear")
	}
}

func TestRequestsAtOnceCannotPassTheAddressLimit(t *testing.T) {
	c := newClient(t)
	for range verify.MaxVerificationsPerIPPerHour - 2 {
		c.from("203.0.113.40").want(t, http.StatusCreated)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := c.from("203.0.113.40")
			mu.Lock()
			codes[r.status]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if codes[http.StatusCreated] != 2 || codes[http.StatusTooManyRequests] != 10 {
		t.Fatalf("with two left and twelve at once: %v", codes)
	}
}
