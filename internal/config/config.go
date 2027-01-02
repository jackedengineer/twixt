// Package config loads and validates process configuration from the
// environment. Configuration is an external input, so it is validated once
// here and trusted everywhere else.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/jackedengineer/twixt/internal/money"
	"github.com/jackedengineer/twixt/internal/sealed"
	"github.com/jackedengineer/twixt/internal/verify"
)

// Env is the deployment environment.
type Env string

// Supported environments.
const (
	Development Env = "development"
	Production  Env = "production"
)

// defaultSESSendRate is what SES allows an account that has just left its
// sandbox: 14 emails a second.
const defaultSESSendRate = 14

// Config is the validated process configuration.
type Config struct {
	Env         Env
	HTTPAddr    string
	DatabaseURL string
	// AllowPrivateWebhookTargets lets webhooks be delivered to http:// URLs
	// and to private addresses such as localhost. True only in development.
	AllowPrivateWebhookTargets bool
	// EmailProvider is what live email is sent through: "ses", "dev"
	// (accepts everything and sends nothing; development only) or empty,
	// which switches live email off.
	EmailProvider string
	// EmailPriceMicros is what one recipient of a live email costs, in
	// micro-rupees.
	EmailPriceMicros int64
	// VerifyEmailPriceMicros is what one verification code sent by email
	// costs, in micro-rupees.
	VerifyEmailPriceMicros int64
	// VerifyFrom is the address verification codes are emailed from.
	VerifyFrom string
	// CodeSecret keys the derivation of live verification codes. It must
	// never be logged, and changing it invalidates every pending code.
	CodeSecret string
	// SESEventsQueueURL is the SQS queue that receives SES delivery,
	// bounce and complaint events. Empty means they are not read.
	SESEventsQueueURL string
	// SESConfigurationSet is attached to every message sent through SES.
	SESConfigurationSet string
	// SESSendRate is the most messages to hand to SES in a second.
	SESSendRate float64
	// DashboardOrigin is where the web app is served from. Only it may use
	// the dashboard routes from a browser.
	DashboardOrigin string
	// PublicURL is this API's own address as browsers reach it. Identity
	// providers send people back to it after sign-in.
	PublicURL string
	// TrustedProxies is how many reverse proxies of our own are in front
	// of the API. The caller's address is read that many entries from the
	// right of X-Forwarded-For; with zero the header is ignored.
	TrustedProxies int
	// Secrets seals the secrets that must be stored readable, such as
	// webhook signing secrets.
	Secrets sealed.Keys
	// Google and GitHub are this application's registrations with each
	// provider. A provider with no client ID is switched off.
	Google, GitHub OAuthClient
	// Razorpay takes payments into wallets.
	Razorpay Razorpay
	// SignupCreditMicros is put in the wallet of each of the first
	// SignupCreditSlots accounts to sign up. Zero gives nothing.
	SignupCreditMicros int64
	SignupCreditSlots  int
	// Operators are the addresses, in lower case, of the people who run
	// this server. Signed in, they can reach every project.
	Operators []string
}

// Razorpay is this application's access to its payment provider.
type Razorpay struct {
	KeyID string
	// KeySecret and WebhookSecret must never be logged.
	KeySecret, WebhookSecret string
	// APIURL replaces the provider's address, for tests on a developer's
	// machine. Empty everywhere else.
	APIURL string
}

// Enabled reports whether customers can add money.
func (r Razorpay) Enabled() bool { return r.KeyID != "" }

// OAuthClient is an application's registration with an identity provider.
type OAuthClient struct {
	ID string
	// Secret must never be logged.
	Secret string
}

// Enabled reports whether the provider is configured.
func (c OAuthClient) Enabled() bool { return c.ID != "" }

// Load reads configuration from environment variables.
func Load() (Config, error) {
	cfg := Config{
		Env:             Env(getenv("TWIXT_ENV", string(Development))),
		HTTPAddr:        getenv("TWIXT_HTTP_ADDR", ":8080"),
		DatabaseURL:     os.Getenv("DATABASE_URL"),
		DashboardOrigin: os.Getenv("TWIXT_DASHBOARD_ORIGIN"),
		PublicURL:       strings.TrimRight(os.Getenv("TWIXT_PUBLIC_URL"), "/"),
		Google:          OAuthClient{ID: os.Getenv("TWIXT_GOOGLE_CLIENT_ID"), Secret: os.Getenv("TWIXT_GOOGLE_CLIENT_SECRET")},
		GitHub:          OAuthClient{ID: os.Getenv("TWIXT_GITHUB_CLIENT_ID"), Secret: os.Getenv("TWIXT_GITHUB_CLIENT_SECRET")},
	}
	if cfg.PublicURL == "" && cfg.Env == Development {
		cfg.PublicURL = "http://localhost:8080"
	}
	if cfg.DashboardOrigin == "" && cfg.Env == Development {
		cfg.DashboardOrigin = "http://localhost:5173"
	}

	cfg.AllowPrivateWebhookTargets = cfg.Env == Development

	var errs []error
	if raw := os.Getenv("TWIXT_TRUSTED_PROXIES"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 8 {
			errs = append(errs, errors.New("TWIXT_TRUSTED_PROXIES must be the number of your own reverse proxies in front of the API, such as 1 behind a load balancer"))
		}
		cfg.TrustedProxies = n
	}
	if credit, slots := os.Getenv("TWIXT_SIGNUP_CREDIT"), os.Getenv("TWIXT_SIGNUP_CREDIT_SLOTS"); credit != "" || slots != "" {
		micros, merr := money.ParseRupees(credit)
		n, nerr := strconv.Atoi(slots)
		if merr != nil || nerr != nil || micros <= 0 || n <= 0 || n > 10000 {
			errs = append(errs, errors.New(`TWIXT_SIGNUP_CREDIT and TWIXT_SIGNUP_CREDIT_SLOTS go together: the rupees each new account's wallet starts with, such as "50", and how many accounts get it, such as "10". Leave both empty to give nothing`))
		}
		cfg.SignupCreditMicros, cfg.SignupCreditSlots = micros, n
	}
	if raw := os.Getenv("TWIXT_OPERATORS"); raw != "" {
		for _, s := range strings.Split(raw, ",") {
			s = strings.TrimSpace(s)
			if a, err := mail.ParseAddress(s); err != nil || a.Address != s {
				errs = append(errs, errors.New("TWIXT_OPERATORS must be email addresses separated by commas: the people who may use the admin screens"))
				break
			}
			cfg.Operators = append(cfg.Operators, strings.ToLower(s))
		}
	}
	cfg.EmailProvider = os.Getenv("TWIXT_EMAIL_PROVIDER")
	cfg.SESConfigurationSet = os.Getenv("TWIXT_SES_CONFIGURATION_SET")
	cfg.SESEventsQueueURL = os.Getenv("TWIXT_SES_EVENTS_QUEUE_URL")
	cfg.SESSendRate = defaultSESSendRate
	if raw := os.Getenv("TWIXT_SES_SEND_RATE"); raw != "" {
		rate, err := strconv.ParseFloat(raw, 64)
		if err != nil || rate < 1 || rate > 10000 {
			errs = append(errs, errors.New("TWIXT_SES_SEND_RATE must be the maximum send rate of your SES account in emails a second, such as 14: the SES console shows it under Account dashboard"))
		}
		cfg.SESSendRate = rate
	}
	switch cfg.EmailProvider {
	case "":
	case "ses", "dev":
		if cfg.EmailProvider == "dev" && cfg.Env != Development {
			errs = append(errs, errors.New(`TWIXT_EMAIL_PROVIDER=dev sends nothing and is only allowed when TWIXT_ENV=development`))
		}
		// No default: a forgotten price must not become free email.
		// Nor may it be zero: the wallet check and the daily spend limit
		// both work in money, so free email would have neither.
		price, err := money.ParseRupees(os.Getenv("TWIXT_EMAIL_PRICE"))
		if err != nil || price <= 0 {
			errs = append(errs, errors.New(`TWIXT_EMAIL_PRICE must be the price of one email recipient in rupees, above zero, such as "0.05"`))
		}
		cfg.EmailPriceMicros = price
		if cfg.VerifyEmailPriceMicros, err = money.ParseRupees(os.Getenv("TWIXT_VERIFY_EMAIL_PRICE")); err != nil || cfg.VerifyEmailPriceMicros <= 0 {
			errs = append(errs, errors.New(`TWIXT_VERIFY_EMAIL_PRICE must be the price of one emailed verification code in rupees, above zero, such as "0.05"`))
		}
		cfg.VerifyFrom, cfg.CodeSecret = os.Getenv("TWIXT_VERIFY_FROM"), os.Getenv("TWIXT_CODE_SECRET")
		if cfg.Env == Development {
			// Stand-ins so a developer's machine needs no setup. They are
			// never used in production, which must set both.
			if cfg.VerifyFrom == "" {
				cfg.VerifyFrom = "Twixt <verify@twixt.test>"
			}
			if cfg.CodeSecret == "" {
				cfg.CodeSecret = "development-only-code-secret-not-for-production"
			}
		}
		if _, err := mail.ParseAddress(cfg.VerifyFrom); err != nil {
			errs = append(errs, errors.New(`TWIXT_VERIFY_FROM must be the address verification codes are sent from, such as "Acme <verify@acme.example>"`))
		}
		if len(cfg.CodeSecret) < verify.MinCodeSecretLength {
			errs = append(errs, fmt.Errorf("TWIXT_CODE_SECRET must be a random string of at least %d characters", verify.MinCodeSecretLength))
		}
	default:
		errs = append(errs, fmt.Errorf(`TWIXT_EMAIL_PROVIDER must be "ses", "dev" or empty, got %q`, cfg.EmailProvider))
	}
	if cfg.Env != Development && cfg.Env != Production {
		errs = append(errs, fmt.Errorf("TWIXT_ENV must be %q or %q, got %q", Development, Production, cfg.Env))
	}
	if u, err := url.Parse(cfg.DashboardOrigin); cfg.DashboardOrigin == "" || err != nil || u.Host == "" || u.Path != "" ||
		(u.Scheme != "https" && cfg.Env != Development) {
		errs = append(errs, errors.New("TWIXT_DASHBOARD_ORIGIN must be the dashboard's origin, such as https://app.twixt.jacked.dev, with no path"))
	}
	if u, err := url.Parse(cfg.PublicURL); cfg.PublicURL == "" || err != nil || u.Host == "" || u.Path != "" ||
		(u.Scheme != "https" && cfg.Env != Development) {
		errs = append(errs, errors.New("TWIXT_PUBLIC_URL must be this API's public address, such as https://api.twixt.jacked.dev, with no path"))
	}
	for name, c := range map[string]OAuthClient{"GOOGLE": cfg.Google, "GITHUB": cfg.GitHub} {
		if (c.ID == "") != (c.Secret == "") {
			errs = append(errs, fmt.Errorf("TWIXT_%s_CLIENT_ID and TWIXT_%s_CLIENT_SECRET must be set together", name, name))
		}
	}
	cfg.Razorpay = Razorpay{
		KeyID: os.Getenv("TWIXT_RAZORPAY_KEY_ID"), KeySecret: os.Getenv("TWIXT_RAZORPAY_KEY_SECRET"),
		WebhookSecret: os.Getenv("TWIXT_RAZORPAY_WEBHOOK_SECRET"), APIURL: os.Getenv("TWIXT_RAZORPAY_API_URL"),
	}
	errs = append(errs, cfg.Razorpay.validate(cfg.Env)...)
	keys := os.Getenv("TWIXT_SECRETS_KEYS")
	if keys == "" && cfg.Env == Development {
		// A fixed key so a developer's machine needs no setup. It is in a
		// public repository and protects nothing; production must set its own.
		keys = base64.StdEncoding.EncodeToString([]byte("twixt-development-only-key-32byt"))
	}
	var kerr error
	if cfg.Secrets, kerr = sealed.ParseKeys(keys); kerr != nil {
		errs = append(errs, errors.New("TWIXT_SECRETS_KEYS must be one or more keys of 32 random bytes in base64, comma-separated, such as `openssl rand -base64 32` prints; the first seals new secrets"))
	}
	switch {
	case cfg.DatabaseURL == "":
		errs = append(errs, errors.New("DATABASE_URL is required"))
	case cfg.Env == Production && !encrypted(cfg.DatabaseURL):
		errs = append(errs, errors.New("DATABASE_URL must not allow an unencrypted connection in production: add sslmode=require, or verify-full with the database's certificate authority"))
	}
	return cfg, errors.Join(errs...)
}

func (r Razorpay) validate(env Env) (errs []error) {
	set := 0
	for _, v := range []string{r.KeyID, r.KeySecret, r.WebhookSecret} {
		if v != "" {
			set++
		}
	}
	if set != 0 && set != 3 {
		errs = append(errs, errors.New("TWIXT_RAZORPAY_KEY_ID, TWIXT_RAZORPAY_KEY_SECRET and TWIXT_RAZORPAY_WEBHOOK_SECRET must be set together"))
	}
	// A test payment moves no money, so in production it would fill a
	// wallet for free. A live key on a developer's machine would take
	// real money into a database that is thrown away.
	want := "rzp_test_"
	if env == Production {
		want = "rzp_live_"
	}
	if r.KeyID != "" && !strings.HasPrefix(r.KeyID, want) {
		errs = append(errs, fmt.Errorf("TWIXT_RAZORPAY_KEY_ID must start with %s when TWIXT_ENV=%s", want, env))
	}
	if r.APIURL != "" && env != Development {
		errs = append(errs, errors.New("TWIXT_RAZORPAY_API_URL is only allowed when TWIXT_ENV=development"))
	}
	return errs
}

// encrypted reports whether every connection made with url uses TLS. The
// driver's default, sslmode=prefer, does not: it quietly falls back to
// plain text when the server or anyone in between declines TLS.
func encrypted(url string) bool {
	c, err := pgconn.ParseConfig(url)
	if err != nil || c.TLSConfig == nil {
		return false
	}
	for _, f := range c.Fallbacks {
		if f.TLSConfig == nil {
			return false
		}
	}
	return true
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
