package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/oauth"
	"github.com/jackedengineer/twixt/internal/operator"
	"github.com/jackedengineer/twixt/internal/project"
	"github.com/jackedengineer/twixt/internal/session"
	"github.com/jackedengineer/twixt/internal/store"
)

// The dashboard's own routes. They serve the web app, not customers'
// servers: a person signs in and a cookie carries the session. They are
// kept apart from /v1 so the public API has exactly one way to
// authenticate.

// DashboardOptions configure the dashboard routes.
type DashboardOptions struct {
	// Origin is where the web app is served from, such as
	// https://app.twixt.jacked.dev. Only this origin may make changes or read
	// responses from a browser.
	Origin string
	// DevSignIn enables signing in as any email without proof. It exists so
	// the dashboard can be developed before an identity provider is wired
	// in, and must be off in production.
	DevSignIn bool
	// InsecureCookies drops the Secure attribute, for http://localhost.
	InsecureCookies bool
	// PublicURL is this API's own address as browsers reach it, such as
	// https://api.twixt.jacked.dev. Providers send people back to it.
	PublicURL string
	// Providers are the identity providers people can sign in with, by name.
	Providers map[string]*oauth.Provider
}

// MaxActiveAPIKeys is how many unrevoked keys a project may have per mode.
const MaxActiveAPIKeys = 20

type dashboard struct {
	providers map[string]*oauth.Provider
	http      *http.Client
	sessions  *session.Service
	operator  *operator.Service
	q         *store.Queries
	opts      DashboardOptions
	log       *slog.Logger
}

var (
	errSessionRequired = httpx.Error{
		Status: http.StatusUnauthorized, Type: httpx.TypeAuthentication, Code: "session_required",
		Message: "You are not signed in.", Suggestion: "Sign in to the dashboard and try again.",
	}
	errOriginNotAllowed = httpx.Error{
		Status: http.StatusForbidden, Type: httpx.TypePermission, Code: "origin_not_allowed",
		Message:    "This request did not come from the dashboard.",
		Suggestion: "Dashboard routes are for the Twixt web app. To call Twixt from your own code, use /v1 with an API key.",
	}
	errProjectNotFound = httpx.Error{
		Status: http.StatusNotFound, Type: httpx.TypeNotFound, Code: "project_not_found",
		Message: "No such project, or you do not have access to it.", Suggestion: "Pick a project from the list in GET /dashboard/session.",
	}
)

// cookieName uses the __Host- prefix when cookies are secure: browsers then
// refuse the cookie unless it is Secure, has Path=/ and no Domain, so a
// sibling subdomain cannot plant one.
func (d dashboard) cookieName() string {
	if d.opts.InsecureCookies {
		return "twixt_session"
	}
	return "__Host-twixt_session"
}

func (d dashboard) setCookie(w http.ResponseWriter, token string, expires time.Time) {
	c := &http.Cookie{ //nolint:gosec // Secure is dropped only for http://localhost in development
		Name: d.cookieName(), Value: token, Path: "/", Expires: expires,
		HttpOnly: true, Secure: !d.opts.InsecureCookies, SameSite: http.SameSiteLaxMode,
	}
	if token == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// guardOrigin is the defence against cross-site requests. A browser sends
// the session cookie with requests other sites trigger, so every request
// that changes something must carry the dashboard's own Origin. It also
// answers CORS, so the web app can be served from a different host than the
// API.
func (d dashboard) guardOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		w.Header().Add("Vary", "Origin")
		if origin == d.opts.Origin {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		}
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			if origin == d.opts.Origin {
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
				w.Header().Set("Access-Control-Max-Age", "600")
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead:
		default:
			if origin != d.opts.Origin {
				httpx.WriteError(w, r, errOriginNotAllowed)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

type sessionCtxKey struct{}

func (d dashboard) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(d.cookieName())
		if err != nil {
			httpx.WriteError(w, r, errSessionRequired)
			return
		}
		sess, err := d.sessions.Lookup(r.Context(), c.Value)
		switch {
		case errors.Is(err, session.ErrNoSession):
			httpx.WriteError(w, r, errSessionRequired)
			return
		case err != nil:
			writeInternalError(w, r, d.log, "session lookup failed", err)
			return
		}
		next.ServeHTTP(w, r.WithContext(contextWithSession(r.Context(), sess)))
	})
}

// requireProject turns /projects/{project_id}/{mode} into the same
// principal an API key yields, after checking the signed-in user can reach
// the project. Everything behind it is tenant-scoped exactly as under /v1.
func (d dashboard) requireProject(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mode := apikey.Mode(chi.URLParam(r, "mode"))
		if mode != apikey.Test && mode != apikey.Live {
			httpx.WriteError(w, r, httpx.ErrNotFound)
			return
		}
		proj, err := d.sessions.Project(r.Context(), sessionFrom(r).UserID, chi.URLParam(r, "project_id"))
		switch {
		case errors.Is(err, session.ErrNoProject):
			httpx.WriteError(w, r, errProjectNotFound)
			return
		case err != nil:
			writeInternalError(w, r, d.log, "project lookup failed", err)
			return
		}
		p := auth.Principal{ProjectID: proj.ID, OrganizationID: proj.OrganizationID, Mode: mode}
		next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
	})
}

type userJSON struct {
	ID     string `json:"id"`
	Object string `json:"object"`
	Email  string `json:"email"`
	Name   string `json:"name"`
}

type projectJSON struct {
	ID             string    `json:"id"`
	Object         string    `json:"object"`
	Name           string    `json:"name"`
	OrganizationID string    `json:"organization_id"`
	CreatedAt      time.Time `json:"created_at"`
}

type sessionJSON struct {
	Object    string        `json:"object"`
	User      userJSON      `json:"user"`
	Projects  []projectJSON `json:"projects"`
	Operator  bool          `json:"operator"`
	ExpiresAt time.Time     `json:"expires_at"`
}

func projectOut(p store.Project) projectJSON {
	return projectJSON{ID: p.ID, Object: "project", Name: p.Name, OrganizationID: p.OrganizationID, CreatedAt: p.CreatedAt}
}

func (d dashboard) writeSession(w http.ResponseWriter, r *http.Request, status int, sess session.Session) {
	projects, err := d.sessions.Projects(r.Context(), sess.UserID)
	if err != nil {
		writeInternalError(w, r, d.log, "list projects failed", err)
		return
	}
	out := sessionJSON{
		Object: "session", ExpiresAt: sess.ExpiresAt, Operator: d.operator.Allows(sess.Email), Projects: make([]projectJSON, len(projects)),
		User: userJSON{ID: sess.UserID, Object: "user", Email: sess.Email, Name: sess.Name},
	}
	for i, p := range projects {
		out.Projects[i] = projectOut(p)
	}
	httpx.WriteJSON(w, status, out)
}

// devSignIn starts a session for any email, with no proof of ownership.
// The route exists only when DashboardOptions.DevSignIn is set.
func (d dashboard) devSignIn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email string `json:"email"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if body.Email == "" {
		body.Email = "dev@twixt.test"
	}
	token, sess, err := d.sessions.SignIn(r.Context(), body.Email, "")
	switch {
	case errors.Is(err, session.ErrInvalidEmail):
		httpx.WriteError(w, r, invalidParam("email", "email is not a valid address.", "Send an address such as you@example.com."))
		return
	case err != nil:
		writeInternalError(w, r, d.log, "sign-in failed", err)
		return
	}
	d.setCookie(w, token, sess.ExpiresAt)
	d.writeSession(w, r, http.StatusCreated, sess)
}

func (d dashboard) getSession(w http.ResponseWriter, r *http.Request) {
	d.writeSession(w, r, http.StatusOK, sessionFrom(r))
}

func (d dashboard) signOut(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(d.cookieName()); err == nil {
		if err := d.sessions.End(r.Context(), c.Value); err != nil {
			writeInternalError(w, r, d.log, "sign-out failed", err)
			return
		}
	}
	d.setCookie(w, "", time.Unix(0, 0))
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"object": "session", "deleted": true})
}

func (d dashboard) renameProject(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	name, err := project.CleanName(body.Name)
	switch {
	case errors.Is(err, project.ErrNameLength):
		httpx.WriteError(w, r, invalidParam("name", "name must be 1 to 40 characters.", "Use the name of the app people sign in to, such as \"Acme\"."))
		return
	case err != nil:
		httpx.WriteError(w, r, invalidParam("name", "This name cannot be used in an email.", "Use letters, spaces and common punctuation, with no web address, email address or phone number. Write \"Acme\", not \"acme.example\"."))
		return
	}
	p, err := d.sessions.RenameProject(r.Context(), sessionFrom(r).UserID, chi.URLParam(r, "project_id"), name)
	switch {
	case errors.Is(err, session.ErrNoProject):
		httpx.WriteError(w, r, errProjectNotFound)
		return
	case err != nil:
		writeInternalError(w, r, d.log, "rename project failed", err)
		return
	}
	// The name is shown to people outside the project, so leave a trace of
	// when it changed.
	d.log.InfoContext(r.Context(), "project renamed", "project_id", p.ID)
	httpx.WriteJSON(w, http.StatusOK, projectOut(p))
}

type apiKeyJSON struct {
	ID         string     `json:"id"`
	Object     string     `json:"object"`
	Name       string     `json:"name"`
	Mode       string     `json:"mode"`
	LastFour   string     `json:"last_four"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
	// Secret is the key itself, returned only by the request that creates it.
	Secret string `json:"secret,omitempty"`
}

func (d dashboard) listAPIKeys(w http.ResponseWriter, r *http.Request) {
	sc := scope(r)
	rows, err := d.q.ListAPIKeys(r.Context(), store.ListAPIKeysParams{ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
	if err != nil {
		writeInternalError(w, r, d.log, "list api keys failed", err)
		return
	}
	data := make([]apiKeyJSON, len(rows))
	for i, k := range rows {
		data[i] = apiKeyJSON{ID: k.ID, Object: "api_key", Name: k.Name, Mode: k.Mode, LastFour: k.LastFour, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt, RevokedAt: k.RevokedAt}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data, "has_more": false})
}

func (d dashboard) createAPIKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > 120 {
		httpx.WriteError(w, r, invalidParam("name", "name must be 1 to 120 characters.", "Name the key after where it runs, such as \"Production API server\"."))
		return
	}
	sc := scope(r)
	n, err := d.q.CountActiveAPIKeys(r.Context(), store.CountActiveAPIKeysParams{ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
	if err != nil {
		writeInternalError(w, r, d.log, "count api keys failed", err)
		return
	}
	if n >= MaxActiveAPIKeys {
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusConflict, Type: httpx.TypeConflict, Code: "api_key_limit_reached",
			Message:    "A project can have at most 20 active keys in each mode.",
			Suggestion: "Revoke a key you no longer use, then create the new one.",
		})
		return
	}
	key, err := apikey.Generate(sc.Mode)
	if err != nil {
		writeInternalError(w, r, d.log, "generate api key failed", err)
		return
	}
	row, err := d.q.CreateAPIKey(r.Context(), store.CreateAPIKeyParams{
		ID: id.New("key"), ProjectID: sc.ProjectID, Name: name, Mode: string(key.Mode), KeyHash: key.Hash, LastFour: key.LastFour,
	})
	if err != nil {
		writeInternalError(w, r, d.log, "create api key failed", err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, apiKeyJSON{
		ID: row.ID, Object: "api_key", Name: row.Name, Mode: row.Mode, LastFour: row.LastFour, CreatedAt: row.CreatedAt, Secret: key.Plaintext,
	})
}

func (d dashboard) revokeAPIKey(w http.ResponseWriter, r *http.Request) {
	sc := scope(r)
	k, err := d.q.RevokeProjectAPIKey(r.Context(), store.RevokeProjectAPIKeyParams{ID: chi.URLParam(r, "id"), ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
	switch {
	case isNoRows(err):
		httpx.WriteError(w, r, httpx.Error{
			Status: http.StatusNotFound, Type: httpx.TypeNotFound, Code: "api_key_not_found", Param: "id",
			Message: "No API key with this id exists in this project and mode.", Suggestion: "Test and live mode have separate keys.",
		})
		return
	case err != nil:
		writeInternalError(w, r, d.log, "revoke api key failed", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, apiKeyJSON{ID: k.ID, Object: "api_key", Name: k.Name, Mode: k.Mode, LastFour: k.LastFour, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt, RevokedAt: k.RevokedAt})
}
