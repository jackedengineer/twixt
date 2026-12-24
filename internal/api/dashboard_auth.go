package api

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/oauth"
)

// Signing in through Google or GitHub.
//
//  1. /auth/{provider}/start sends the browser to the provider and leaves a
//     short-lived cookie holding a random state and a PKCE verifier.
//  2. The provider sends the browser back to /auth/{provider}/callback.
//     The state in the URL must match the one in the cookie, which proves
//     the answer belongs to a sign-in this browser started. Without that
//     check an attacker could sign a victim in to the attacker's account.
//  3. The code is exchanged, the provider says who it is, a session starts
//     and the browser goes to the dashboard.
//
// The browser is only ever redirected to the provider or to the configured
// dashboard origin, never to an address taken from the request.

const (
	oauthCookie = "twixt_oauth"
	oauthPath   = "/dashboard/auth"
	oauthWindow = 10 * time.Minute
)

func (d dashboard) setOAuthCookie(w http.ResponseWriter, value string) {
	c := &http.Cookie{ //nolint:gosec // Secure is dropped only for http://localhost in development
		Name: oauthCookie, Value: value, Path: oauthPath, MaxAge: int(oauthWindow.Seconds()),
		HttpOnly: true, Secure: !d.opts.InsecureCookies, SameSite: http.SameSiteLaxMode,
	}
	if value == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func (d dashboard) redirectURI(provider string) string {
	return d.opts.PublicURL + oauthPath + "/" + provider + "/callback"
}

// authProviders tells the sign-in page which buttons to show.
func (d dashboard) authProviders(w http.ResponseWriter, _ *http.Request) {
	names := make([]string, 0, len(d.providers))
	for name := range d.providers {
		names = append(names, name)
	}
	slices.Sort(names)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"object": "auth_providers", "providers": names, "dev_sign_in": d.opts.DevSignIn})
}

func (d dashboard) authStart(w http.ResponseWriter, r *http.Request) {
	p, ok := d.providers[chi.URLParam(r, "provider")]
	if !ok {
		httpx.WriteError(w, r, httpx.ErrNotFound)
		return
	}
	state, err1 := oauth.NewSecret()
	verifier, err2 := oauth.NewSecret()
	if err := errors.Join(err1, err2); err != nil {
		writeInternalError(w, r, d.log, "oauth secret generation failed", err)
		return
	}
	d.setOAuthCookie(w, p.Name+"|"+state+"|"+verifier)
	http.Redirect(w, r, p.AuthCodeURL(state, verifier, d.redirectURI(p.Name)), http.StatusFound)
}

func (d dashboard) authCallback(w http.ResponseWriter, r *http.Request) {
	// Whatever happens, this attempt's state is spent.
	d.setOAuthCookie(w, "")
	fail := func(code, why string) {
		d.log.WarnContext(r.Context(), "sign-in failed", "request_id", httpx.RequestID(r.Context()), "reason", code, "detail", why)
		http.Redirect(w, r, d.opts.Origin+"/sign-in?error="+url.QueryEscape(code), http.StatusFound)
	}

	name := chi.URLParam(r, "provider")
	p, ok := d.providers[name]
	if !ok {
		httpx.WriteError(w, r, httpx.ErrNotFound)
		return
	}
	q := r.URL.Query()
	c, err := r.Cookie(oauthCookie)
	if err != nil {
		fail("state_mismatch", "no state cookie")
		return
	}
	parts := strings.Split(c.Value, "|")
	if len(parts) != 3 || parts[0] != name || q.Get("state") == "" ||
		subtle.ConstantTimeCompare([]byte(parts[1]), []byte(q.Get("state"))) != 1 {
		fail("state_mismatch", "state does not match")
		return
	}
	if q.Get("error") != "" || q.Get("code") == "" {
		// The person declined, or the provider refused. Its error text is
		// not echoed anywhere.
		fail("access_denied", "provider returned no code")
		return
	}

	id, err := p.Authenticate(r.Context(), d.http, q.Get("code"), parts[2], d.redirectURI(name))
	switch {
	case errors.Is(err, oauth.ErrNoVerifiedEmail):
		fail("email_unverified", "provider has no verified email")
		return
	case err != nil:
		fail("exchange_failed", err.Error())
		return
	}
	if len(id.Name) > 120 {
		id.Name = ""
	}
	token, sess, err := d.sessions.SignInWith(r.Context(), name, id.Subject, id.Email, id.Name)
	if err != nil {
		d.log.ErrorContext(r.Context(), "sign-in failed", "request_id", httpx.RequestID(r.Context()), "error", err)
		http.Redirect(w, r, d.opts.Origin+"/sign-in?error=sign_in_failed", http.StatusFound)
		return
	}
	d.setCookie(w, token, sess.ExpiresAt)
	http.Redirect(w, r, d.opts.Origin+"/", http.StatusFound)
}
