// Package auth authenticates API requests by secret key and exposes who is
// calling to the handlers behind it.
package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/store"
)

// Principal is the authenticated caller. Every query a handler runs must be
// scoped by ProjectID; that is what keeps tenants apart.
type Principal struct {
	KeyID          string
	ProjectID      string
	OrganizationID string
	Mode           apikey.Mode
}

type ctxKey struct{}

// From returns the caller for a request that passed Require.
func From(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

// WithPrincipal returns a context carrying p. Require does this for real
// requests; it is exported so other packages can test code that sits behind
// authentication.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// KeyStore is the part of the database auth needs.
type KeyStore interface {
	GetAPIKeyByHash(ctx context.Context, keyHash []byte) (store.GetAPIKeyByHashRow, error)
	TouchAPIKey(ctx context.Context, id string) error
}

var (
	errMissing = httpx.Error{
		Status:     http.StatusUnauthorized,
		Type:       httpx.TypeAuthentication,
		Code:       "missing_api_key",
		Message:    "No API key was provided.",
		Suggestion: "Send your key in the Authorization header: 'Authorization: Bearer sk_test_...'.",
	}
	errInvalid = httpx.Error{
		Status:     http.StatusUnauthorized,
		Type:       httpx.TypeAuthentication,
		Code:       "invalid_api_key",
		Message:    "The API key provided is not valid.",
		Suggestion: "Check for a truncated or mistyped key. Keys start with sk_test_ or sk_live_ and can be created in the dashboard.",
	}
	// errPlaceholder is errInvalid for the commonest way to get it: running
	// an example as written. The code is the same, the advice is not.
	errPlaceholder = httpx.Error{
		Status:     http.StatusUnauthorized,
		Type:       httpx.TypeAuthentication,
		Code:       "invalid_api_key",
		Message:    "The API key provided is the placeholder from an example, not a key.",
		Suggestion: "In the examples, sk_test_... and sk_live_... stand for your own key. Put your key in its place. A key is shown once, when it is created: if you no longer have yours, create another in the dashboard under API keys.",
	}
	errRevoked = httpx.Error{
		Status:     http.StatusUnauthorized,
		Type:       httpx.TypeAuthentication,
		Code:       "revoked_api_key",
		Message:    "This API key has been revoked.",
		Suggestion: "Create a new key in the dashboard and update your configuration.",
	}
)

// Require rejects requests without a valid, unrevoked API key.
func Require(keys KeyStore, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			presented, ok := bearer(r.Header.Get("Authorization"))
			if !ok {
				w.Header().Set("WWW-Authenticate", `Bearer realm="twixt"`)
				httpx.WriteError(w, r, errMissing)
				return
			}
			if placeholder(presented) {
				httpx.WriteError(w, r, errPlaceholder)
				return
			}
			mode, err := apikey.Parse(presented)
			if err != nil {
				httpx.WriteError(w, r, errInvalid)
				return
			}

			row, err := keys.GetAPIKeyByHash(r.Context(), apikey.Hash(presented))
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				httpx.WriteError(w, r, errInvalid)
				return
			case err != nil:
				log.ErrorContext(r.Context(), "api key lookup failed",
					"request_id", httpx.RequestID(r.Context()), "error", err)
				httpx.WriteError(w, r, httpx.ErrInternal)
				return
			}
			// The stored mode is authoritative; a mismatch with the prefix
			// would mean a corrupted row, so treat the key as invalid.
			if row.Mode != string(mode) {
				httpx.WriteError(w, r, errInvalid)
				return
			}
			if row.RevokedAt != nil {
				httpx.WriteError(w, r, errRevoked)
				return
			}

			if err := keys.TouchAPIKey(r.Context(), row.ID); err != nil {
				// Last-used is a convenience for the dashboard; failing to
				// record it must not fail the request.
				log.WarnContext(r.Context(), "could not record api key use",
					"request_id", httpx.RequestID(r.Context()), "error", err)
			}

			p := Principal{
				KeyID:          row.ID,
				ProjectID:      row.ProjectID,
				OrganizationID: row.OrganizationID,
				Mode:           mode,
			}
			next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
		})
	}
}

// placeholder reports whether presented is what the examples print where a
// key goes, such as sk_live_..., and not a key someone mistyped.
func placeholder(presented string) bool {
	return strings.HasSuffix(presented, "...") || strings.HasSuffix(presented, "…")
}

func bearer(header string) (string, bool) {
	scheme, token, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}
