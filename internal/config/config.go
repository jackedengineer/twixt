// Package config loads and validates process configuration from the
// environment. Configuration is an external input, so it is validated once
// here and trusted everywhere else.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/jackedengineer/twixt/internal/money"
)

// Env is the deployment environment.
type Env string

// Supported environments.
const (
	Development Env = "development"
	Production  Env = "production"
)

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
	// SESConfigurationSet is attached to every message sent through SES.
	SESConfigurationSet string
	// DashboardOrigin is where the web app is served from. Only it may use
	// the dashboard routes from a browser.
	DashboardOrigin string
	// PublicURL is this API's own address as browsers reach it. Identity
	// providers send people back to it after sign-in.
	PublicURL string
	// Google and GitHub are this application's registrations with each
	// provider. A provider with no client ID is switched off.
	Google, GitHub OAuthClient
}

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
	cfg.EmailProvider = os.Getenv("TWIXT_EMAIL_PROVIDER")
	cfg.SESConfigurationSet = os.Getenv("TWIXT_SES_CONFIGURATION_SET")
	switch cfg.EmailProvider {
	case "":
	case "ses", "dev":
		if cfg.EmailProvider == "dev" && cfg.Env != Development {
			errs = append(errs, errors.New(`TWIXT_EMAIL_PROVIDER=dev sends nothing and is only allowed when TWIXT_ENV=development`))
		}
		// No default: a forgotten price must not become free email.
		price, err := money.ParseRupees(os.Getenv("TWIXT_EMAIL_PRICE"))
		if err != nil {
			errs = append(errs, errors.New(`TWIXT_EMAIL_PRICE must be the price of one email recipient in rupees, such as "0.05"`))
		}
		cfg.EmailPriceMicros = price
	default:
		errs = append(errs, fmt.Errorf(`TWIXT_EMAIL_PROVIDER must be "ses", "dev" or empty, got %q`, cfg.EmailProvider))
	}
	if cfg.Env != Development && cfg.Env != Production {
		errs = append(errs, fmt.Errorf("TWIXT_ENV must be %q or %q, got %q", Development, Production, cfg.Env))
	}
	if u, err := url.Parse(cfg.DashboardOrigin); cfg.DashboardOrigin == "" || err != nil || u.Host == "" || u.Path != "" ||
		(u.Scheme != "https" && cfg.Env != Development) {
		errs = append(errs, errors.New("TWIXT_DASHBOARD_ORIGIN must be the dashboard's origin, such as https://app.twixt.in, with no path"))
	}
	if u, err := url.Parse(cfg.PublicURL); cfg.PublicURL == "" || err != nil || u.Host == "" || u.Path != "" ||
		(u.Scheme != "https" && cfg.Env != Development) {
		errs = append(errs, errors.New("TWIXT_PUBLIC_URL must be this API's public address, such as https://api.twixt.in, with no path"))
	}
	for name, c := range map[string]OAuthClient{"GOOGLE": cfg.Google, "GITHUB": cfg.GitHub} {
		if (c.ID == "") != (c.Secret == "") {
			errs = append(errs, fmt.Errorf("TWIXT_%s_CLIENT_ID and TWIXT_%s_CLIENT_SECRET must be set together", name, name))
		}
	}
	if cfg.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	return cfg, errors.Join(errs...)
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
