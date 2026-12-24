package api_test

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/domain"
	"github.com/jackedengineer/twixt/internal/id"
)

// fakeRegistrar stands in for the mail provider's domain registry.
type fakeRegistrar struct {
	mu          sync.Mutex
	status      map[string]string // by name; absent means not registered
	provisioned map[string]int
	removed     map[string]int
	err         error
}

var registrar = &fakeRegistrar{status: map[string]string{}, provisioned: map[string]int{}, removed: map[string]int{}}

func (f *fakeRegistrar) Provision(_ context.Context, name string) ([]domain.Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.status[name] = domain.StatusPending
	f.provisioned[name]++
	return []domain.Record{{Type: "CNAME", Name: "tok1._domainkey." + name, Value: "tok1.dkim.provider.example"}}, nil
}

func (f *fakeRegistrar) Check(_ context.Context, name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.status[name]; ok {
		return s, nil
	}
	return domain.StatusFailed, nil
}

func (f *fakeRegistrar) Remove(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.status, name)
	f.removed[name]++
	return nil
}

func (f *fakeRegistrar) set(name, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status[name] = status
}

func (f *fakeRegistrar) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func (f *fakeRegistrar) count(m map[string]int, name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return m[name]
}

// uniqueDomain is a name no other test uses.
func uniqueDomain() string { return id.New("d")[2:] + ".example" }

func (c *client) addDomain(name string) reply {
	return c.do(http.MethodPost, "/v1/domains", obj{"name": name})
}

func (c *client) verifyDomain(domainID string) reply {
	return c.do(http.MethodPost, "/v1/domains/"+domainID+"/verify", nil)
}

func TestATestDomainRehearsesTheWholeFlow(t *testing.T) {
	c := newClient(t)
	r := c.addDomain("Mail.Acme.Example.")
	r.want(t, http.StatusCreated, "object", "domain", "mode", "test", "name", "mail.acme.example", "status", "pending", "verified_at", nil)
	if n := len(r.body["dns_records"].([]any)); n != 3 {
		t.Fatalf("%d DNS records, want 3", n)
	}
	domainID := r.body["id"].(string)
	// Adding it again returns the same domain.
	c.addDomain("mail.acme.example").want(t, http.StatusOK, "id", domainID)

	v := c.verifyDomain(domainID)
	v.want(t, http.StatusOK, "status", "verified")
	if v.body["verified_at"] == nil {
		t.Error("verified_at is not set")
	}
	c.do(http.MethodGet, "/v1/events?object_id="+domainID, nil).want(t, http.StatusOK, "data.0.type", "domain.verified", "data.0.data.status", "verified")
	// Checking again changes nothing and announces nothing.
	c.verifyDomain(domainID).want(t, http.StatusOK, "status", "verified")
	if n := len(c.do(http.MethodGet, "/v1/events?object_id="+domainID, nil).body["data"].([]any)); n != 1 {
		t.Fatalf("%d events after a repeated check, want 1", n)
	}

	c.do(http.MethodGet, "/v1/domains", nil).want(t, http.StatusOK, "data.0.id", domainID, "has_more", false)
	c.do(http.MethodDelete, "/v1/domains/"+domainID, nil).want(t, http.StatusOK, "deleted", true)
	c.do(http.MethodGet, "/v1/domains/"+domainID, nil).want(t, http.StatusNotFound, "error.code", "domain_not_found")
	c.do(http.MethodDelete, "/v1/domains/"+domainID, nil).want(t, http.StatusNotFound, "error.code", "domain_not_found")

	f := c.addDomain(domain.TestDomainFails)
	c.verifyDomain(f.body["id"].(string)).want(t, http.StatusOK, "status", "failed", "verified_at", nil)
}

func TestDomainNamesAreValidated(t *testing.T) {
	c := newClient(t)
	c.addDomain("").want(t, http.StatusBadRequest, "error.code", "parameter_missing", "error.param", "name")
	for _, bad := range []string{"localhost", "https://acme.example", "acme.example/path", "asha@acme.example", "acme..example", "-acme.example", "192.168.1.1", "acme.example:25", "ácme.example", "*.acme.example"} {
		c.addDomain(bad).want(t, http.StatusBadRequest, "error.code", "parameter_invalid", "error.param", "name")
	}
}

func TestAProjectCanHaveTenDomains(t *testing.T) {
	c := newClient(t)
	for range domain.MaxPerProject {
		c.addDomain(uniqueDomain()).want(t, http.StatusCreated)
	}
	c.addDomain(uniqueDomain()).want(t, http.StatusConflict, "error.code", "domain_limit_reached")
}

func TestALiveDomainIsRegisteredVerifiedAndRemoved(t *testing.T) {
	c := newClient(t).another(apikey.Live)
	name := uniqueDomain()
	r := c.addDomain(name)
	r.want(t, http.StatusCreated, "mode", "live", "status", "pending",
		"dns_records.0.type", "CNAME", "dns_records.0.name", "tok1._domainkey."+name, "dns_records.0.value", "tok1.dkim.provider.example")
	domainID := r.body["id"].(string)

	// The records are not published yet.
	c.verifyDomain(domainID).want(t, http.StatusOK, "status", "pending")
	registrar.set(name, domain.StatusVerified)
	c.verifyDomain(domainID).want(t, http.StatusOK, "status", "verified")
	c.do(http.MethodGet, "/v1/events?object_id="+domainID, nil).want(t, http.StatusOK, "data.0.type", "domain.verified")

	// Adding it again must not register it again: that would change its records.
	c.addDomain(name).want(t, http.StatusOK, "id", domainID, "status", "verified")
	if n := registrar.count(registrar.provisioned, name); n != 1 {
		t.Fatalf("registered %d times, want 1", n)
	}

	c.do(http.MethodDelete, "/v1/domains/"+domainID, nil).want(t, http.StatusOK)
	if n := registrar.count(registrar.removed, name); n != 1 {
		t.Fatalf("registration removed %d times, want 1", n)
	}
}

func TestALiveDomainBelongsToOneProject(t *testing.T) {
	a := newClient(t).another(apikey.Live)
	b := a.another(apikey.Live)
	name := uniqueDomain()
	ra := a.addDomain(name)
	ra.want(t, http.StatusCreated)
	b.addDomain(name).want(t, http.StatusConflict, "error.code", "domain_taken", "error.param", "name")
	if n := registrar.count(registrar.provisioned, name); n != 1 {
		t.Fatalf("the second project's request reached the provider (%d registrations)", n)
	}
	// Nor can the second project see or act on the first one's domain.
	domainID := ra.body["id"].(string)
	b.do(http.MethodGet, "/v1/domains/"+domainID, nil).want(t, http.StatusNotFound)
	b.verifyDomain(domainID).want(t, http.StatusNotFound)
	b.do(http.MethodDelete, "/v1/domains/"+domainID, nil).want(t, http.StatusNotFound)
	if n := len(b.do(http.MethodGet, "/v1/domains", nil).body["data"].([]any)); n != 0 {
		t.Fatalf("the second project lists %d domains", n)
	}
	// The same name in test mode is a separate thing and stays available.
	a.another(apikey.Test).addDomain(name).want(t, http.StatusCreated)
	// Twixt's own sending domain cannot be claimed.
	b.addDomain("mail.twixt.test").want(t, http.StatusConflict, "error.code", "domain_taken")
}

func TestAFailedLiveDomainGivesUpItsNameAndCanRestart(t *testing.T) {
	a := newClient(t).another(apikey.Live)
	b := a.another(apikey.Live)
	name := uniqueDomain()
	ra := a.addDomain(name)
	registrar.set(name, domain.StatusFailed)
	a.verifyDomain(ra.body["id"].(string)).want(t, http.StatusOK, "status", "failed")
	a.do(http.MethodGet, "/v1/events?object_id="+ra.body["id"].(string), nil).want(t, http.StatusOK, "data.0.type", "domain.failed")

	// The name is free again, and claiming it replaces the registration.
	rb := b.addDomain(name)
	rb.want(t, http.StatusCreated, "status", "pending")
	if n := registrar.count(registrar.provisioned, name); n != 2 {
		t.Fatalf("registered %d times, want 2", n)
	}
	// The first project cannot take it back, check it or disturb it.
	a.addDomain(name).want(t, http.StatusConflict, "error.code", "domain_taken")
	registrar.set(name, domain.StatusVerified)
	a.verifyDomain(ra.body["id"].(string)).want(t, http.StatusOK, "status", "failed")
	a.do(http.MethodDelete, "/v1/domains/"+ra.body["id"].(string), nil).want(t, http.StatusOK)
	if n := registrar.count(registrar.removed, name); n != 0 {
		t.Fatal("deleting the failed claim removed the new owner's registration")
	}
	b.verifyDomain(rb.body["id"].(string)).want(t, http.StatusOK, "status", "verified")

	// A failed domain nobody else took restarts in place.
	own := uniqueDomain()
	r := a.addDomain(own)
	registrar.set(own, domain.StatusFailed)
	a.verifyDomain(r.body["id"].(string))
	a.addDomain(own).want(t, http.StatusOK, "id", r.body["id"], "status", "pending")
}

func TestAProviderFailureAddsNothing(t *testing.T) {
	c := newClient(t).another(apikey.Live)
	name := uniqueDomain()
	registrar.fail(errors.New("provider: down"))
	r := c.addDomain(name)
	registrar.fail(nil)
	r.want(t, http.StatusInternalServerError, "error.type", "api_error")
	if n := len(c.do(http.MethodGet, "/v1/domains", nil).body["data"].([]any)); n != 0 {
		t.Fatal("a domain was stored although the provider failed")
	}
	c.addDomain(name).want(t, http.StatusCreated)
}

func TestTheWorkerVerifiesDomainsWithoutBeingAsked(t *testing.T) {
	c := newClient(t).another(apikey.Live)
	name := uniqueDomain()
	domainID := c.addDomain(name).body["id"].(string)
	registrar.set(name, domain.StatusVerified)
	svc := domain.New(c.pool, domain.Options{Provider: registrar})

	// Looked at a moment ago, so not due yet.
	if _, err := svc.CheckDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.do(http.MethodGet, "/v1/domains/"+domainID, nil).want(t, http.StatusOK, "status", "pending")

	c.exec("UPDATE domains SET checked_at = now() - interval '2 minutes' WHERE id = $1", domainID)
	if _, err := svc.CheckDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.do(http.MethodGet, "/v1/domains/"+domainID, nil).want(t, http.StatusOK, "status", "verified")

	// A verified domain whose records are later removed stops being usable.
	registrar.set(name, domain.StatusFailed)
	c.exec("UPDATE domains SET checked_at = now() - interval '2 days' WHERE id = $1", domainID)
	if _, err := svc.CheckDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.do(http.MethodGet, "/v1/domains/"+domainID, nil).want(t, http.StatusOK, "status", "failed")
	c.do(http.MethodGet, "/v1/events?object_id="+domainID, nil).want(t, http.StatusOK, "data.0.type", "domain.failed", "data.1.type", "domain.verified")
}

func TestLiveEmailNeedsAVerifiedDomain(t *testing.T) {
	c := newClient(t).another(apikey.Live)
	c.exec("UPDATE projects SET live_enabled_at = now() WHERE id = $1", c.proj.id)
	c.topUp(1_000_000)
	name := uniqueDomain()
	from := func(addr string) obj { return welcome(obj{"from": addr}) }

	c.send(from("login@"+name)).want(t, http.StatusBadRequest, "error.code", "domain_not_verified", "error.param", "from")
	domainID := c.addDomain(name).body["id"].(string)
	c.send(from("login@"+name)).want(t, http.StatusBadRequest, "error.code", "domain_not_verified")
	c.wantBalance("1.00", "0.00", "0.00")

	registrar.set(name, domain.StatusVerified)
	c.verifyDomain(domainID)
	c.send(from("Acme <Login@"+name+">")).want(t, http.StatusCreated, "status", "queued")
	c.send(from("login@mail."+name)).want(t, http.StatusCreated)                                       // a subdomain
	c.send(from("login@not"+name)).want(t, http.StatusBadRequest, "error.code", "domain_not_verified") // only looks alike
	c.send(from("login@"+name+".evil.example")).want(t, http.StatusBadRequest, "error.code", "domain_not_verified")

	// Another project's verified domain is no use.
	other := c.another(apikey.Live)
	other.exec("UPDATE projects SET live_enabled_at = now() WHERE id = $1", other.proj.id)
	other.topUp(1_000_000)
	other.send(from("login@"+name)).want(t, http.StatusBadRequest, "error.code", "domain_not_verified")

	// Test mode sends from anywhere.
	c.another(apikey.Test).send(from("login@"+name)).want(t, http.StatusCreated)

	c.do(http.MethodDelete, "/v1/domains/"+domainID, nil)
	c.send(from("login@"+name)).want(t, http.StatusBadRequest, "error.code", "domain_not_verified")
}
