// Package api wires HTTP routes to handlers.
package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/domain"
	"github.com/jackedengineer/twixt/internal/email"
	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/idempotency"
	"github.com/jackedengineer/twixt/internal/oauth"
	"github.com/jackedengineer/twixt/internal/operator"
	"github.com/jackedengineer/twixt/internal/payment"
	"github.com/jackedengineer/twixt/internal/session"
	"github.com/jackedengineer/twixt/internal/store"
	"github.com/jackedengineer/twixt/internal/verify"
	"github.com/jackedengineer/twixt/internal/webhook"
)

// Pinger reports whether the database is reachable.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Deps are the collaborators the HTTP layer needs.
type Deps struct {
	Log  *slog.Logger
	DB   Pinger
	Keys auth.KeyStore
	Idem idempotency.Store
	// Verify runs phone and email verifications.
	Verify *verify.Service
	// Email sends transactional email.
	Email *email.Service
	// Domains manages sending domains.
	Domains *domain.Service
	// Webhooks manages endpoints and reads events.
	Webhooks *webhook.Service
	// Sessions signs people in to the dashboard. Nil disables its routes.
	Sessions *session.Service
	// Payments adds money to wallets. Nil, or one with no provider,
	// switches that off.
	Payments *payment.Service
	// PaymentWebhookSecret checks webhooks from the payment provider.
	// Empty means they are not accepted.
	PaymentWebhookSecret string
	// Operator is what the people who run this server can do to any
	// project. Nil, or one naming nobody, hides its routes from everyone.
	Operator *operator.Service
	// Queries is direct database access for the balance and for
	// dashboard-only resources.
	Queries *store.Queries
	// Dashboard configures the dashboard routes.
	Dashboard DashboardOptions
	// Limits bound request rates. The zero value sets no limits.
	Limits Limits
	// Version names this build; /healthz reports it so a deploy can be
	// confirmed from outside.
	Version string
}

// NewRouter returns the root handler.
func NewRouter(d Deps) http.Handler {
	r := chi.NewRouter()
	r.Use(httpx.WithRequestID)
	r.Use(httpx.AccessLog(d.Log))
	r.Use(httpx.Recover(d.Log))
	r.Use(httpx.SecurityHeaders)
	r.Use(httpx.LimitBody)

	r.NotFound(func(w http.ResponseWriter, r *http.Request) { httpx.WriteError(w, r, httpx.ErrNotFound) })
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) { httpx.WriteError(w, r, httpx.ErrMethodNotAllowed) })

	// Liveness: the process is up. Readiness: it can serve traffic.
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": d.Version})
	})
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := d.DB.Ping(r.Context()); err != nil {
			d.Log.ErrorContext(r.Context(), "readiness check failed", "error", err)
			httpx.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	if d.PaymentWebhookSecret != "" {
		// Its signature is its authentication.
		r.Post("/webhooks/razorpay", razorpayWebhook(d.Payments, d.PaymentWebhookSecret, d.Log))
	}

	r.Route("/v1", func(r chi.Router) {
		r.Use(limitBadKeys(d.Limits.BadKeys, d.Limits.TrustedProxies))
		r.Use(auth.Require(d.Keys, d.Log))
		// Before idempotency, so a refused request does not use up its key.
		r.Use(limit(d.Limits.API, func(r *http.Request) string {
			p := scope(r)
			return p.ProjectID + ":" + string(p.Mode)
		}, errProjectTooFast, true))
		r.Use(idempotency.Middleware(d.Idem, d.Log))
		r.Get("/whoami", whoami)

		resources(r, d, true)
	})

	if d.Sessions != nil {
		dash := dashboard{sessions: d.Sessions, q: d.Queries, opts: d.Dashboard, log: d.Log, operator: d.Operator, providers: d.Dashboard.Providers, http: oauth.NewClient()}
		r.Route("/dashboard", func(r chi.Router) {
			r.Use(dash.guardOrigin)
			r.Get("/auth/providers", dash.authProviders)
			r.Group(func(r chi.Router) {
				r.Use(limit(d.Limits.SignIn, func(r *http.Request) string {
					return httpx.ClientIP(r, d.Limits.TrustedProxies)
				}, errAddressTooFast, false))
				r.Get("/auth/{provider}/start", dash.authStart)
				r.Get("/auth/{provider}/callback", dash.authCallback)
				if d.Dashboard.DevSignIn {
					r.Post("/session/dev", dash.devSignIn)
				}
			})
			r.Group(func(r chi.Router) {
				r.Use(dash.requireSession)
				r.Use(limit(d.Limits.Dashboard, func(r *http.Request) string { return sessionFrom(r).UserID }, errUserTooFast, false))
				r.Get("/session", dash.getSession)
				r.Delete("/session", dash.signOut)
				r.Post("/projects/{project_id}/rename", dash.renameProject)
				r.Route("/admin", func(r chi.Router) {
					r.Use(dash.requireOperator)
					adm := admin{svc: d.Operator, log: d.Log}
					r.Get("/summary", adm.summary)
					r.Get("/projects", adm.list)
					r.Post("/projects/{project_id}/credit", adm.credit)
					r.Post("/projects/{project_id}/suspend", adm.suspend)
					r.Post("/projects/{project_id}/resume", adm.resume)
					r.Post("/projects/{project_id}/spend_limit", adm.spendLimit)
				})
				r.Route("/projects/{project_id}/{mode}", func(r chi.Router) {
					r.Use(dash.requireProject)
					// The dashboard reads what the API recorded and manages
					// configuration. It does not send messages.
					resources(r, d, false)
					r.Get("/api_keys", dash.listAPIKeys)
					r.Post("/api_keys", dash.createAPIKey)
					r.Post("/api_keys/{id}/revoke", dash.revokeAPIKey)
					top := topUps{svc: d.Payments, log: d.Log}
					r.Get("/top_ups/options", top.options)
					r.Post("/top_ups", top.create)
					r.Post("/top_ups/{id}/check", top.check)
				})
			})
		})
	}

	return r
}

// resources registers the routes for verifications, emails, domains,
// events and webhook endpoints. They are the same handlers under /v1 and under the
// dashboard; only how the caller was identified differs. sending adds the
// routes that send or act on messages.
func resources(r chi.Router, d Deps, sending bool) {
	v := verifications{svc: d.Verify, log: d.Log}
	e := emails{svc: d.Email, log: d.Log}
	if sending {
		r.Post("/verifications", v.create)
		r.Post("/verifications/{id}/check", v.check)
		r.Post("/verifications/{id}/resend", v.resend)
		r.Post("/verifications/{id}/cancel", v.cancel)
		r.Post("/emails", e.send)
	}
	r.Get("/verifications", v.list)
	r.Get("/verifications/{id}", v.get)

	bal := balance{q: d.Queries, log: d.Log}
	r.Get("/balance", bal.get)
	r.Get("/balance/transactions", bal.transactions)

	r.Get("/emails", e.list)
	r.Get("/emails/{id}", e.get)
	r.Get("/emails/{id}/content", e.content)
	r.Post("/suppressions", e.suppress)
	r.Get("/suppressions", e.listSuppressions)
	r.Delete("/suppressions/{id}", e.unsuppress)

	dom := domains{svc: d.Domains, log: d.Log}
	r.Post("/domains", dom.create)
	r.Get("/domains", dom.list)
	r.Get("/domains/{id}", dom.get)
	r.Post("/domains/{id}/verify", dom.verify)
	r.Delete("/domains/{id}", dom.delete)

	wh := webhooks{svc: d.Webhooks, log: d.Log}
	r.Post("/webhook_endpoints", wh.createEndpoint)
	r.Get("/webhook_endpoints", wh.listEndpoints)
	r.Get("/webhook_endpoints/{id}", wh.getEndpoint)
	r.Delete("/webhook_endpoints/{id}", wh.deleteEndpoint)
	r.Get("/events", wh.listEvents)
	r.Get("/events/{id}", wh.getEvent)
}

type whoamiResponse struct {
	Object         string `json:"object"`
	ProjectID      string `json:"project_id"`
	OrganizationID string `json:"organization_id"`
	KeyID          string `json:"key_id"`
	Mode           string `json:"mode"`
}

// whoami lets a developer or agent confirm a key works and see which project
// and mode it belongs to, without side effects.
func whoami(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.From(r.Context())
	if !ok {
		httpx.WriteError(w, r, httpx.ErrInternal)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, whoamiResponse{
		Object:         "identity",
		ProjectID:      p.ProjectID,
		OrganizationID: p.OrganizationID,
		KeyID:          p.KeyID,
		Mode:           string(p.Mode),
	})
}
