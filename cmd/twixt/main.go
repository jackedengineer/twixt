// Command twixt runs the Twixt API and its operational subcommands.
//
// Run it with no arguments to list them.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/db"
	"github.com/jackedengineer/twixt/internal/api"
	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/billing"
	"github.com/jackedengineer/twixt/internal/config"
	"github.com/jackedengineer/twixt/internal/domain"
	"github.com/jackedengineer/twixt/internal/email"
	"github.com/jackedengineer/twixt/internal/email/ses"
	"github.com/jackedengineer/twixt/internal/guard"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/job"
	"github.com/jackedengineer/twixt/internal/ledger"
	"github.com/jackedengineer/twixt/internal/money"
	"github.com/jackedengineer/twixt/internal/oauth"
	"github.com/jackedengineer/twixt/internal/operator"
	"github.com/jackedengineer/twixt/internal/payment"
	"github.com/jackedengineer/twixt/internal/ratelimit"
	"github.com/jackedengineer/twixt/internal/razorpay"
	"github.com/jackedengineer/twixt/internal/session"
	"github.com/jackedengineer/twixt/internal/store"
	"github.com/jackedengineer/twixt/internal/tidy"
	"github.com/jackedengineer/twixt/internal/verify"
	"github.com/jackedengineer/twixt/internal/webhook"
)

// version names this build. Releases set it at link time with
// -ldflags "-X main.version=v1.2.3"; anything else is a local build.
var version = "dev"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("version", version)
	if err := run(log, os.Args[1:]); err != nil {
		log.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger, args []string) error {
	if len(args) == 0 || (len(args) != 1 && args[0] != "admin") {
		return errors.New(usage)
	}
	if args[0] == "version" {
		fmt.Println(version)
		return nil
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch args[0] {
	case "api":
		return serve(ctx, log, cfg)
	case "worker":
		return work(ctx, log, cfg)
	case "migrate":
		return migrate(ctx, cfg)
	case "seed":
		return seed(ctx, cfg)
	case "admin":
		return admin(ctx, log, cfg, args[1:])
	}
	return fmt.Errorf("unknown command %q", args[0])
}

const usage = `usage: twixt <command>

  api                                      serve HTTP
  worker                                   send queued email, deliver webhooks
  migrate                                  apply database migrations
  seed                                     create a development project
  version                                  print this build's version
  admin suspend <project_id>               stop a project's live sending
  admin resume <project_id>                switch a suspended project's live sending back on
  admin spend-limit <project_id> <rupees>  set what a project may spend on live messages in a day
  admin top-up <project_id> <rupees> <ref> add money to a project's wallet
  admin refund <top_up_id> <rupees>        return money paid online to the customer`

// admin runs an operator action. Each but refund is safe to repeat.
func admin(ctx context.Context, log *slog.Logger, cfg config.Config, args []string) error {
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer pool.Close()

	switch {
	case len(args) == 2 && (args[0] == "suspend" || args[0] == "resume"):
		// Fails for a project that does not exist, so a mistyped id is not
		// mistaken for one that was already in that state.
		if _, err := store.New(pool).GetProjectSending(ctx, args[1]); err != nil {
			return fmt.Errorf("no project %q", args[1])
		}
		if args[0] == "suspend" {
			did, err := billing.Suspend(ctx, pool, args[1], billing.SuspendedManual)
			if err != nil {
				return err
			}
			log.Info("project suspended from live sending", "project_id", args[1], "changed", did)
			return nil
		}
		did, err := billing.Resume(ctx, pool, args[1])
		if err != nil {
			return err
		}
		log.Info("project's live sending resumed", "project_id", args[1], "changed", did)
		return nil
	case len(args) == 3 && args[0] == "spend-limit":
		micros, err := money.ParseRupees(args[2])
		if err != nil {
			return err
		}
		n, err := store.New(pool).SetProjectSpendCap(ctx, store.SetProjectSpendCapParams{ID: args[1], CapMicros: micros})
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("no project %q", args[1])
		}
		log.Info("daily spend limit set", "project_id", args[1], "amount", money.FromMicros(micros).Amount)
		return nil
	case len(args) == 3 && args[0] == "refund":
		if !cfg.Razorpay.Enabled() {
			return errors.New("no payment provider is configured")
		}
		micros, err := money.ParseRupees(args[2])
		if err != nil {
			return err
		}
		r, err := paymentService(pool, cfg, log).Refund(ctx, args[1], micros)
		if err != nil {
			return err
		}
		log.Info("refund queued; the worker sends it to the payment provider", "refund_id", r.ID, "top_up_id", r.TopUpID, "amount", money.FromMicros(micros).Amount)
		return nil
	case len(args) == 4 && args[0] == "top-up":
		micros, err := money.ParseRupees(args[2])
		if err != nil {
			return err
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
		// The reference identifies the payment, so repeating the command
		// with the same one cannot add the money twice.
		if err := ledger.TopUp(ctx, tx, args[1], micros, args[3]); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		log.Info("wallet topped up", "project_id", args[1], "amount", money.FromMicros(micros).Amount, "reference", args[3])
		return nil
	}
	return errors.New(usage)
}

// paymentService returns the service that takes payments, switched off when
// no provider is configured.
func paymentService(pool *pgxpool.Pool, cfg config.Config, log *slog.Logger) *payment.Service {
	var client *razorpay.Client
	if cfg.Razorpay.Enabled() {
		client = razorpay.New(cfg.Razorpay.KeyID, cfg.Razorpay.KeySecret, cfg.Razorpay.APIURL)
	}
	return payment.New(pool, client, log)
}

// domainService returns the sending-domain service, registering live
// domains with the configured mail provider.
func domainService(ctx context.Context, pool *pgxpool.Pool, cfg config.Config) (*domain.Service, error) {
	opts := domain.Options{}
	if a, err := mail.ParseAddress(cfg.VerifyFrom); err == nil {
		// Nobody may claim the domain Twixt's own codes are sent from.
		opts.Reserved = []string{strings.ToLower(a.Address[strings.LastIndex(a.Address, "@")+1:])}
	}
	switch cfg.EmailProvider {
	case "ses":
		p, err := ses.NewDomains(ctx, ses.Options{ConfigurationSet: cfg.SESConfigurationSet})
		if err != nil {
			return nil, err
		}
		opts.Provider = p
	case "dev":
		opts.Provider = domain.AcceptAll{}
	}
	return domain.New(pool, opts), nil
}

func verifyOptions(cfg config.Config) verify.Options {
	return verify.Options{Live: cfg.EmailProvider != "", EmailPriceMicros: cfg.VerifyEmailPriceMicros, CodeSecret: []byte(cfg.CodeSecret)}
}

// emailSender returns what live email is sent through, or nil when live
// email is switched off.
func emailSender(ctx context.Context, cfg config.Config) (email.Sender, error) {
	switch cfg.EmailProvider {
	case "ses":
		return ses.New(ctx, ses.Options{ConfigurationSet: cfg.SESConfigurationSet, SendRate: cfg.SESSendRate})
	case "dev":
		return email.AcceptAll{}, nil
	}
	return nil, nil
}

func serve(ctx context.Context, log *slog.Logger, cfg config.Config) error {
	if cfg.Env == config.Production && !cfg.Google.Enabled() && !cfg.GitHub.Enabled() {
		return errors.New("config: nobody could sign in to the dashboard: set TWIXT_GOOGLE_CLIENT_ID and TWIXT_GOOGLE_CLIENT_SECRET, or the TWIXT_GITHUB_ pair")
	}
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer pool.Close()
	domains, err := domainService(ctx, pool, cfg)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           newHandler(log, pool, cfg, domains),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}

	errc := make(chan error, 1)
	go func() {
		log.Info("api listening", "addr", cfg.HTTPAddr, "env", cfg.Env)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	// Let in-flight requests finish before the process exits.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	log.Info("shutting down")
	return srv.Shutdown(shutdownCtx)
}

func newHandler(log *slog.Logger, pool *pgxpool.Pool, cfg config.Config, domains *domain.Service) http.Handler {
	q := store.New(pool)
	providers := map[string]*oauth.Provider{}
	if cfg.Google.Enabled() {
		providers["google"] = oauth.Google(cfg.Google.ID, cfg.Google.Secret)
	}
	if cfg.GitHub.Enabled() {
		providers["github"] = oauth.GitHub(cfg.GitHub.ID, cfg.GitHub.Secret)
	}
	return api.NewRouter(api.Deps{
		Version: version,
		Log:     log, DB: db.NewReadiness(pool), Keys: q, Idem: q,
		Verify:   verify.New(pool, verifyOptions(cfg)),
		Email:    email.New(pool, email.Options{Live: cfg.EmailProvider != "", PriceMicros: cfg.EmailPriceMicros}),
		Domains:  domains,
		Webhooks: webhook.New(pool, webhook.Options{AllowPrivateTargets: cfg.AllowPrivateWebhookTargets, Secrets: cfg.Secrets}),
		Sessions: session.New(pool, session.Options{SignupCreditMicros: cfg.SignupCreditMicros, SignupCreditSlots: cfg.SignupCreditSlots}), Queries: q,
		Payments: paymentService(pool, cfg, log), PaymentWebhookSecret: cfg.Razorpay.WebhookSecret,
		Operator: operator.New(pool, operator.Options{Emails: cfg.Operators, SignupCreditSlots: cfg.SignupCreditSlots}),
		Dashboard: api.DashboardOptions{
			Origin: cfg.DashboardOrigin, PublicURL: cfg.PublicURL, Providers: providers,
			// Signing in with no proof of identity is for local development.
			DevSignIn:       cfg.Env == config.Development,
			InsecureCookies: cfg.Env == config.Development,
		},
		Limits: api.Limits{
			// The figures the API contract promises.
			API: ratelimit.New(ratelimit.Limit{Rate: 20, Burst: 40}),
			// A wrong key is a mistake to fix, not something to retry.
			BadKeys: ratelimit.New(ratelimit.Limit{Rate: 0.5, Burst: 30}),
			// Far more than a person signs in, far less than a script.
			SignIn: ratelimit.New(ratelimit.Limit{Rate: 1, Burst: 60}),
			// The web app refreshes several lists every few seconds.
			Dashboard:      ratelimit.New(ratelimit.Limit{Rate: 20, Burst: 80}),
			TrustedProxies: cfg.TrustedProxies,
		},
	})
}

// work runs the background worker: it sends queued live email and codes,
// reads what the mail provider reports about them, delivers webhooks,
// expires verifications nobody has asked about, deletes idempotency keys
// and sign-ins that have expired, and watches domains, sending and payments. Each job has a loop of its own. Any number of
// workers can run at once; they share the load without repeating each
// other's work.
func work(ctx context.Context, log *slog.Logger, cfg config.Config) error {
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer pool.Close()

	verifications := verify.New(pool, verifyOptions(cfg))
	domains, err := domainService(ctx, pool, cfg)
	if err != nil {
		return err
	}
	jobs := []job.Job{
		{Name: "expire verifications", Every: time.Second, Run: verifications.ExpireDue},
		{Name: "check domains", Every: time.Second, Run: domains.CheckDue},
		{Name: "check sending", Every: time.Second, Run: guard.New(pool, log, guard.DefaultRules).RunOnce},
		{Name: "delete what has expired", Every: time.Minute, Run: tidy.New(pool, tidy.Batch).RunOnce},
	}
	sender, err := emailSender(ctx, cfg)
	if err != nil {
		return err
	}
	if sender != nil {
		jobs = append(jobs,
			// Looked for more often than the rest: someone is waiting at a
			// form for each code.
			job.Job{Name: "send codes", Every: 250 * time.Millisecond, Run: verify.NewDeliverer(pool, sender, verifyOptions(cfg), cfg.VerifyFrom, log).RunOnce},
			job.Job{Name: "send emails", Every: time.Second, Run: email.NewDeliverer(pool, sender, log).RunOnce},
		)
	}
	if cfg.EmailProvider == "ses" && cfg.SESEventsQueueURL != "" {
		events, err := ses.NewEvents(ctx, cfg.SESEventsQueueURL)
		if err != nil {
			return err
		}
		emails := email.New(pool, email.Options{})
		// Each service applies the reports about its own messages and
		// ignores the rest.
		record := func(ctx context.Context, r email.Report) error {
			return errors.Join(emails.Record(ctx, r), verifications.Record(ctx, r))
		}
		// A poll waits on the queue for a report, so an empty queue is
		// asked again at once, and two loops keep up with a busy one.
		jobs = append(jobs, job.Job{Name: "read delivery reports", Every: time.Second, Workers: 2, Run: func(ctx context.Context) (int, error) {
			return events.Poll(ctx, record)
		}})
	}
	webhooks := webhook.NewWorker(pool, log, webhook.Options{AllowPrivateTargets: cfg.AllowPrivateWebhookTargets, Secrets: cfg.Secrets})
	// Brings stored signing secrets up to the current key: after sealing
	// was introduced, and after a key rotation.
	if n, err := webhooks.SealSecrets(ctx); err != nil {
		return err
	} else if n > 0 {
		log.Info("webhook secrets sealed with the current key", "count", n)
	}
	jobs = append(jobs,
		job.Job{Name: "dispatch events", Every: time.Second, Run: webhooks.Dispatch},
		job.Job{Name: "deliver webhooks", Every: time.Second, Workers: webhook.Senders, Run: webhooks.DeliverNext},
	)
	if payments := paymentService(pool, cfg, log); payments.Enabled() {
		jobs = append(jobs, job.Job{Name: "follow payments", Every: time.Second, Run: payments.RunOnce})
	}
	log.Info("worker running", "env", cfg.Env, "email_provider", cfg.EmailProvider, "delivery_reports", cfg.SESEventsQueueURL != "", "payments", cfg.Razorpay.Enabled())
	job.Run(ctx, log, jobs...)
	log.Info("worker stopped")
	return nil
}

func migrate(ctx context.Context, cfg config.Config) error {
	return db.Migrate(ctx, cfg.DatabaseURL)
}

// seed creates an organization, a project and a test key for local work.
// The key is printed once; only its hash is stored.
func seed(ctx context.Context, cfg config.Config) error {
	if cfg.Env != config.Development {
		return errors.New("seed only runs when TWIXT_ENV=development")
	}
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	q := store.New(tx)
	org, err := q.CreateOrganization(ctx, store.CreateOrganizationParams{ID: id.New("org"), Name: "Development"})
	if err != nil {
		return err
	}
	proj, err := q.CreateProject(ctx, store.CreateProjectParams{ID: id.New("proj"), OrganizationID: org.ID, Name: "Default"})
	if err != nil {
		return err
	}
	// The dashboard's development sign-in uses this address by default, so
	// the seeded project is what you see when you open it.
	user, err := q.UpsertUser(ctx, store.UpsertUserParams{ID: id.New("usr"), Email: "dev@twixt.test", Name: "Developer"})
	if err != nil {
		return err
	}
	if err := q.AddOrganizationMember(ctx, store.AddOrganizationMemberParams{OrganizationID: org.ID, UserID: user.ID}); err != nil {
		return err
	}
	key, err := apikey.Generate(apikey.Test)
	if err != nil {
		return err
	}
	if _, err := q.CreateAPIKey(ctx, store.CreateAPIKeyParams{
		ID:        id.New("key"),
		ProjectID: proj.ID,
		Name:      "Local development",
		Mode:      string(key.Mode),
		KeyHash:   key.Hash,
		LastFour:  key.LastFour,
	}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}

	fmt.Printf("project: %s\ntest key (shown once): %s\n", proj.ID, key.Plaintext)
	return nil
}
