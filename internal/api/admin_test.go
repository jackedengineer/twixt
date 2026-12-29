package api_test

import (
	"net/http"
	"testing"

	"github.com/jackedengineer/twixt/internal/id"
)

// signInAs signs in with a given address, such as the operator's.
func signInAs(t *testing.T, c *client, email string) *browser {
	t.Helper()
	b := &browser{client: c, origin: dashboardOrigin}
	r := b.do(http.MethodPost, "/session/dev", obj{"email": email})
	r.want(t, http.StatusCreated, "object", "session")
	b.cookie = cookieFrom(r)
	b.project = at(r.body, "projects", 0, "id").(string)
	return b
}

// actions counts what operators did to a project.
func (c *client) actions(projectID, action string) int {
	return c.rows("SELECT count(*) FROM operator_actions o JOIN users u ON u.id = o.user_id WHERE o.project_id = $1 AND o.action = $2 AND u.email = $3", projectID, action, operatorEmail)
}

func TestAdminRoutesDoNotExistForAnyoneElse(t *testing.T) {
	c := newClient(t)
	person, op := signIn(t, c), signInAs(t, c, operatorEmail)
	own := "/admin/projects/" + person.project // not even for their own project
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/admin/summary", nil},
		{http.MethodGet, "/admin/projects", nil},
		{http.MethodPost, own + "/credit", obj{"amount": "50", "reference": id.New("r")}},
		{http.MethodPost, own + "/suspend", nil},
		{http.MethodPost, own + "/resume", nil},
		{http.MethodPost, own + "/spend_limit", obj{"amount": "100"}},
	} {
		person.do(r.method, r.path, r.body).want(t, http.StatusNotFound, "error.code", "route_not_found")
		// An API key is not a session, whoever's it is.
		c.do(r.method, "/dashboard"+r.path, r.body, "Origin", dashboardOrigin).want(t, http.StatusUnauthorized, "error.code", "session_required")
	}
	person.do(http.MethodGet, "/session", nil).want(t, http.StatusOK, "operator", false)
	person.do(http.MethodGet, person.in("live", "/balance"), nil).want(t, http.StatusOK, "available.amount", "0.00", "live", true, "daily_spend_limit.amount", "5.00")
	op.do(http.MethodGet, "/session", nil).want(t, http.StatusOK, "operator", true)

	// Another site cannot make an operator's browser do it either.
	op.origin = "https://evil.example"
	op.do(http.MethodPost, own+"/suspend", nil).want(t, http.StatusForbidden, "error.code", "origin_not_allowed")
}

func TestAnOperatorGivesCredit(t *testing.T) {
	c := newClient(t)
	person, other, op := signIn(t, c), signIn(t, c), signInAs(t, c, operatorEmail)
	credit := "/admin/projects/" + person.project + "/credit"
	ref := id.New("r")

	op.do(http.MethodPost, credit, obj{"amount": "50", "reference": ref}).want(t, http.StatusOK, "object", "admin_project", "id", person.project, "available.amount", "50.00")
	// A second click, or a retry after a lost answer, adds nothing.
	op.do(http.MethodPost, credit, obj{"amount": "50.00", "reference": ref}).want(t, http.StatusOK, "available.amount", "50.00")
	op.do(http.MethodPost, credit, obj{"amount": "100", "reference": ref}).want(t, http.StatusBadRequest, "error.param", "reference")
	op.do(http.MethodPost, credit, obj{"amount": "10.50", "reference": id.New("r")}).want(t, http.StatusOK, "available.amount", "60.50")

	// The person sees it in their wallet, and as an event.
	person.do(http.MethodGet, person.in("live", "/balance"), nil).want(t, http.StatusOK, "available.amount", "60.50")
	person.do(http.MethodGet, person.in("live", "/balance/transactions"), nil).want(t, http.StatusOK, "data.0.type", "credit", "data.0.amount.amount", "10.50", "data.1.amount.amount", "50.00")
	person.do(http.MethodGet, person.in("live", "/events?type=balance.credited"), nil).want(t, http.StatusOK, "data.0.data.amount.amount", "10.50")
	other.do(http.MethodGet, other.in("live", "/balance"), nil).want(t, http.StatusOK, "available.amount", "0.00")
	if n := c.actions(person.project, "credit"); n != 2 {
		t.Fatalf("%d credits recorded, want 2", n)
	}

	for _, amount := range []string{"", "0", "-5", "1000.01", "1e3", "0.001", "fifty"} {
		op.do(http.MethodPost, credit, obj{"amount": amount, "reference": id.New("r")}).want(t, http.StatusBadRequest, "error.param", "amount")
	}
	op.do(http.MethodPost, credit, obj{"amount": "50", "reference": "short"}).want(t, http.StatusBadRequest, "error.param", "reference")
	op.do(http.MethodPost, "/admin/projects/proj_nope/credit", obj{"amount": "50", "reference": id.New("r")}).want(t, http.StatusNotFound, "error.code", "project_not_found")
}

func TestAnOperatorStopsAndLimitsSending(t *testing.T) {
	c := newClient(t)
	person, op := signIn(t, c), signInAs(t, c, operatorEmail)
	at := "/admin/projects/" + person.project

	op.do(http.MethodPost, at+"/suspend", nil).want(t, http.StatusOK, "live", false, "suspension.reason", "manual")
	op.do(http.MethodPost, at+"/suspend", nil).want(t, http.StatusOK, "live", false)
	person.do(http.MethodGet, person.in("live", "/balance"), nil).want(t, http.StatusOK, "live", false, "suspension.reason", "manual")
	op.do(http.MethodPost, at+"/resume", nil).want(t, http.StatusOK, "live", true, "suspension", nil)
	person.do(http.MethodGet, person.in("live", "/events"), nil).want(t, http.StatusOK, "data.0.type", "project.resumed", "data.1.type", "project.suspended")

	op.do(http.MethodPost, at+"/spend_limit", obj{"amount": "100"}).want(t, http.StatusOK, "daily_spend_limit.amount", "100.00")
	person.do(http.MethodGet, person.in("live", "/balance"), nil).want(t, http.StatusOK, "daily_spend_limit.amount", "100.00")
	op.do(http.MethodPost, at+"/spend_limit", obj{"amount": "10001"}).want(t, http.StatusBadRequest, "error.param", "amount")

	// Only what changed something is recorded.
	for action, want := range map[string]int{"suspend": 1, "resume": 1, "spend_limit": 1} {
		if n := c.actions(person.project, action); n != want {
			t.Errorf("%d of %s recorded, want %d", n, action, want)
		}
	}
	for _, path := range []string{"/suspend", "/resume"} {
		op.do(http.MethodPost, "/admin/projects/proj_nope"+path, nil).want(t, http.StatusNotFound, "error.code", "project_not_found")
	}
}

func TestAnOperatorFindsProjects(t *testing.T) {
	c := newClient(t)
	op := signInAs(t, c, operatorEmail)
	word := id.New("u")[2:] // in no other test's addresses
	first, second := signInAs(t, c, word+"-a@example.com"), signInAs(t, c, word+"-b@example.com")

	r := op.do(http.MethodGet, "/admin/projects?q="+word, nil)
	r.want(t, http.StatusOK, "data.0.id", second.project, "data.1.id", first.project, "data.1.owners.0", word+"-a@example.com", "data.0.sending.sent", 0.0, "has_more", false)
	if n := len(at(r.body, "data").([]any)); n != 2 {
		t.Fatalf("found %d projects, want 2", n)
	}
	op.do(http.MethodGet, "/admin/projects?limit=1&q="+word, nil).want(t, http.StatusOK, "data.0.id", second.project, "has_more", true)
	op.do(http.MethodGet, "/admin/projects?limit=1&q="+word+"&starting_after="+second.project, nil).want(t, http.StatusOK, "data.0.id", first.project, "has_more", false)
	op.do(http.MethodGet, "/admin/projects?q="+first.project, nil).want(t, http.StatusOK, "data.0.id", first.project, "has_more", false)
	op.do(http.MethodGet, "/admin/projects?q=%25", nil).want(t, http.StatusOK, "has_more", false) // not a wildcard
	op.do(http.MethodGet, "/admin/projects?starting_after=proj_nope", nil).want(t, http.StatusBadRequest, "error.param", "starting_after")
	op.do(http.MethodGet, "/admin/summary", nil).want(t, http.StatusOK, "object", "admin_summary", "signup_credit_slots", 10.0)
}

func TestAnOperatorSeesHowAProjectsSendingGoes(t *testing.T) {
	c := liveClient(t, 5)
	c.useCode()
	op := signInAs(t, c, operatorEmail)
	op.do(http.MethodGet, "/admin/projects?q="+c.proj.id, nil).want(t, http.StatusOK, "data.0.id", c.proj.id, "data.0.sending.sent", 1.0, "data.0.sending.bounced", 0.0)
}
