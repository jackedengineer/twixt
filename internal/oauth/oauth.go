// Package oauth signs a person in through Google or GitHub.
//
// It implements the OAuth 2.0 authorization-code flow with PKCE, and
// nothing more: redirect the browser to the provider, exchange the code it
// comes back with, and ask the provider who the person is. The only thing
// Twixt keeps from the exchange is the identity; the access token is used
// once and dropped.
//
// The flow is written out here, on the standard library, instead of pulling
// in a general OAuth client: two providers and one grant type do not
// justify a dependency in the sign-in path.
package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrExchange means the provider did not accept the authorization code.
	ErrExchange = errors.New("oauth: code exchange failed")
	// ErrNoVerifiedEmail means the provider would not vouch for an email
	// address. Accounts are found by email, so an unverified one must never
	// sign anyone in: it would let a person claim someone else's address.
	ErrNoVerifiedEmail = errors.New("oauth: no verified email")
)

// Identity is who the provider says signed in.
type Identity struct {
	// Subject is the provider's stable id for the account.
	Subject string
	// Email is an address the provider has verified.
	Email string
	Name  string
}

// Provider is one identity provider and this application's registration
// with it.
type Provider struct {
	Name         string
	ClientID     string
	ClientSecret string
	AuthURL      string
	TokenURL     string
	Scopes       []string
	// identity asks the provider who an access token belongs to.
	identity func(ctx context.Context, c *http.Client, p *Provider, token string) (Identity, error)
	// apiURL is the base for identity requests.
	apiURL string
}

// Google returns the Google provider.
func Google(clientID, clientSecret string) *Provider {
	return &Provider{ //nolint:gosec // a public endpoint URL, not a credential
		Name: "google", ClientID: clientID, ClientSecret: clientSecret,
		AuthURL:  "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL: "https://oauth2.googleapis.com/token",
		Scopes:   []string{"openid", "email", "profile"},
		apiURL:   "https://openidconnect.googleapis.com",
		identity: googleIdentity,
	}
}

// GitHub returns the GitHub provider.
func GitHub(clientID, clientSecret string) *Provider {
	return &Provider{ //nolint:gosec // a public endpoint URL, not a credential
		Name: "github", ClientID: clientID, ClientSecret: clientSecret,
		AuthURL:  "https://github.com/login/oauth/authorize",
		TokenURL: "https://github.com/login/oauth/access_token",
		Scopes:   []string{"read:user", "user:email"},
		apiURL:   "https://api.github.com",
		identity: githubIdentity,
	}
}

// WithEndpoints returns a copy of p that talks to other URLs. Tests use it
// to stand in for the provider.
func (p *Provider) WithEndpoints(authURL, tokenURL, apiURL string) *Provider {
	c := *p
	c.AuthURL, c.TokenURL, c.apiURL = authURL, tokenURL, apiURL
	return &c
}

// NewSecret returns a random URL-safe string, for a state value or a PKCE
// verifier.
func NewSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// AuthCodeURL is where to send the browser. state ties the provider's
// answer to this browser; verifier is the PKCE secret, sent now only as its
// SHA-256, so a stolen authorization code is useless without it.
func (p *Provider) AuthCodeURL(state, verifier, redirectURI string) string {
	challenge := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {p.ClientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {strings.Join(p.Scopes, " ")},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}
	return p.AuthURL + "?" + q.Encode()
}

// Authenticate exchanges an authorization code and returns who signed in.
func (p *Provider) Authenticate(ctx context.Context, c *http.Client, code, verifier, redirectURI string) (Identity, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {p.ClientID},
		"client_secret": {p.ClientSecret},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return Identity{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	// GitHub answers 200 with an error body, so success is having a token.
	if err := do(c, req, &tok); err != nil || tok.AccessToken == "" {
		return Identity{}, ErrExchange
	}
	id, err := p.identity(ctx, c, p, tok.AccessToken)
	if err != nil {
		return Identity{}, err
	}
	id.Email = strings.ToLower(strings.TrimSpace(id.Email))
	if id.Subject == "" || id.Email == "" {
		return Identity{}, ErrNoVerifiedEmail
	}
	return id, nil
}

func googleIdentity(ctx context.Context, c *http.Client, p *Provider, token string) (Identity, error) {
	var u struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
	}
	if err := get(ctx, c, p.apiURL+"/v1/userinfo", token, &u); err != nil {
		return Identity{}, err
	}
	if !u.EmailVerified {
		return Identity{}, ErrNoVerifiedEmail
	}
	return Identity{Subject: u.Sub, Email: u.Email, Name: u.Name}, nil
}

func githubIdentity(ctx context.Context, c *http.Client, p *Provider, token string) (Identity, error) {
	var u struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	if err := get(ctx, c, p.apiURL+"/user", token, &u); err != nil {
		return Identity{}, err
	}
	// The profile's public email may be unverified or absent; the emails
	// list says which address is primary and verified.
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := get(ctx, c, p.apiURL+"/user/emails", token, &emails); err != nil {
		return Identity{}, err
	}
	name := u.Name
	if name == "" {
		name = u.Login
	}
	for _, e := range emails {
		if e.Primary && e.Verified {
			return Identity{Subject: strconv.FormatInt(u.ID, 10), Email: e.Email, Name: name}, nil
		}
	}
	return Identity{}, ErrNoVerifiedEmail
}

func get(ctx context.Context, c *http.Client, endpoint, token string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	return do(c, req, dst)
}

// do sends req and decodes a JSON answer. Errors never include the
// response body, which could hold a token.
func do(c *http.Client, req *http.Request, dst any) error {
	res, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("oauth: %s unreachable", req.URL.Host)
	}
	defer res.Body.Close() //nolint:errcheck // nothing to do if close fails
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("oauth: %s answered %d", req.URL.Host, res.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(dst); err != nil {
		return fmt.Errorf("oauth: %s sent an unreadable answer", req.URL.Host)
	}
	return nil
}

// NewClient returns the HTTP client for talking to providers.
func NewClient() *http.Client { return &http.Client{Timeout: 10 * time.Second} }
