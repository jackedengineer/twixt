// Package config loads and validates process configuration from the
// environment. Configuration is an external input, so it is validated once
// here and trusted everywhere else.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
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
	// DashboardOrigin is where the web app is served from. Only it may use
	// the dashboard routes from a browser.
	DashboardOrigin string
}

// Load reads configuration from environment variables.
func Load() (Config, error) {
	cfg := Config{
		Env:             Env(getenv("TWIXT_ENV", string(Development))),
		HTTPAddr:        getenv("TWIXT_HTTP_ADDR", ":8080"),
		DatabaseURL:     os.Getenv("DATABASE_URL"),
		DashboardOrigin: os.Getenv("TWIXT_DASHBOARD_ORIGIN"),
	}
	if cfg.DashboardOrigin == "" && cfg.Env == Development {
		cfg.DashboardOrigin = "http://localhost:5173"
	}

	cfg.AllowPrivateWebhookTargets = cfg.Env == Development

	var errs []error
	if cfg.Env != Development && cfg.Env != Production {
		errs = append(errs, fmt.Errorf("TWIXT_ENV must be %q or %q, got %q", Development, Production, cfg.Env))
	}
	if u, err := url.Parse(cfg.DashboardOrigin); cfg.DashboardOrigin == "" || err != nil || u.Host == "" || u.Path != "" ||
		(u.Scheme != "https" && cfg.Env != Development) {
		errs = append(errs, errors.New("TWIXT_DASHBOARD_ORIGIN must be the dashboard's origin, such as https://app.twixt.in, with no path"))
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
