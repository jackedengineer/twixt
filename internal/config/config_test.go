package config

import (
	"slices"
	"strings"
	"testing"
)

// production is a complete, valid production environment. Each test
// changes one thing about it.
var production = map[string]string{
	"TWIXT_ENV":                "production",
	"DATABASE_URL":             "postgres://twixt:pw@db.internal:5432/twixt?sslmode=require",
	"TWIXT_DASHBOARD_ORIGIN":   "https://app.twixt.example",
	"TWIXT_PUBLIC_URL":         "https://api.twixt.example",
	"TWIXT_EMAIL_PROVIDER":     "ses",
	"TWIXT_EMAIL_PRICE":        "0.05",
	"TWIXT_VERIFY_EMAIL_PRICE": "0.04",
	"TWIXT_VERIFY_FROM":        "Twixt <verify@twixt.example>",
	"TWIXT_CODE_SECRET":        "a-long-random-secret-that-is-not-a-real-one-0123456789",
	"TWIXT_TRUSTED_PROXIES":    "1",
	"TWIXT_SECRETS_KEYS":       "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
}

// every variable Load reads, so a test starts from nothing whatever the
// developer's shell holds.
var all = []string{
	"TWIXT_ENV", "TWIXT_HTTP_ADDR", "DATABASE_URL", "TWIXT_DASHBOARD_ORIGIN", "TWIXT_PUBLIC_URL",
	"TWIXT_GOOGLE_CLIENT_ID", "TWIXT_GOOGLE_CLIENT_SECRET", "TWIXT_GITHUB_CLIENT_ID", "TWIXT_GITHUB_CLIENT_SECRET",
	"TWIXT_TRUSTED_PROXIES", "TWIXT_EMAIL_PROVIDER", "TWIXT_EMAIL_PRICE", "TWIXT_VERIFY_EMAIL_PRICE",
	"TWIXT_VERIFY_FROM", "TWIXT_CODE_SECRET", "TWIXT_SES_CONFIGURATION_SET", "TWIXT_SES_EVENTS_QUEUE_URL", "TWIXT_SES_SEND_RATE",
	"TWIXT_SECRETS_KEYS", "TWIXT_RAZORPAY_KEY_ID", "TWIXT_RAZORPAY_KEY_SECRET", "TWIXT_RAZORPAY_WEBHOOK_SECRET", "TWIXT_RAZORPAY_API_URL",
	"TWIXT_SIGNUP_CREDIT", "TWIXT_SIGNUP_CREDIT_SLOTS", "TWIXT_OPERATORS",
}

func load(t *testing.T, base map[string]string, change map[string]string) (Config, error) {
	t.Helper()
	for _, k := range all {
		t.Setenv(k, "")
	}
	for k, v := range base {
		t.Setenv(k, v)
	}
	for k, v := range change {
		t.Setenv(k, v)
	}
	return Load()
}

func TestAProductionEnvironmentLoads(t *testing.T) {
	cfg, err := load(t, production, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Env != Production || cfg.AllowPrivateWebhookTargets || cfg.TrustedProxies != 1 || cfg.EmailPriceMicros != 50_000 {
		t.Fatalf("unexpected config: %+v", cfg.Env)
	}
}

func TestDevelopmentNeedsOnlyADatabase(t *testing.T) {
	cfg, err := load(t, map[string]string{"DATABASE_URL": "postgres://localhost/twixt?sslmode=disable"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Env != Development || cfg.DashboardOrigin == "" || cfg.PublicURL == "" {
		t.Fatalf("development defaults missing: %+v", cfg)
	}
}

// A mistake in production configuration must stop the process at startup,
// with a message that names the variable, not surface later as a leak or
// an outage.
func TestProductionRefusesUnsafeSettings(t *testing.T) {
	for name, tc := range map[string]struct {
		change map[string]string
		want   string
	}{
		"database in plain text":        {map[string]string{"DATABASE_URL": "postgres://twixt:pw@db.internal/twixt?sslmode=disable"}, "DATABASE_URL"},
		"database may fall back":        {map[string]string{"DATABASE_URL": "postgres://twixt:pw@db.internal/twixt"}, "DATABASE_URL"},
		"database prefers encryption":   {map[string]string{"DATABASE_URL": "postgres://twixt:pw@db.internal/twixt?sslmode=prefer"}, "DATABASE_URL"},
		"no database":                   {map[string]string{"DATABASE_URL": ""}, "DATABASE_URL"},
		"dashboard over http":           {map[string]string{"TWIXT_DASHBOARD_ORIGIN": "http://app.twixt.example"}, "TWIXT_DASHBOARD_ORIGIN"},
		"no dashboard origin":           {map[string]string{"TWIXT_DASHBOARD_ORIGIN": ""}, "TWIXT_DASHBOARD_ORIGIN"},
		"api over http":                 {map[string]string{"TWIXT_PUBLIC_URL": "http://api.twixt.example"}, "TWIXT_PUBLIC_URL"},
		"provider that sends nothing":   {map[string]string{"TWIXT_EMAIL_PROVIDER": "dev"}, "TWIXT_EMAIL_PROVIDER"},
		"no price":                      {map[string]string{"TWIXT_EMAIL_PRICE": ""}, "TWIXT_EMAIL_PRICE"},
		"free email":                    {map[string]string{"TWIXT_EMAIL_PRICE": "0"}, "TWIXT_EMAIL_PRICE"},
		"free codes":                    {map[string]string{"TWIXT_VERIFY_EMAIL_PRICE": "0.00"}, "TWIXT_VERIFY_EMAIL_PRICE"},
		"no code secret":                {map[string]string{"TWIXT_CODE_SECRET": ""}, "TWIXT_CODE_SECRET"},
		"short code secret":             {map[string]string{"TWIXT_CODE_SECRET": "short"}, "TWIXT_CODE_SECRET"},
		"no verification sender":        {map[string]string{"TWIXT_VERIFY_FROM": ""}, "TWIXT_VERIFY_FROM"},
		"client id without its secret":  {map[string]string{"TWIXT_GOOGLE_CLIENT_ID": "id"}, "TWIXT_GOOGLE_CLIENT_SECRET"},
		"no secrets key":                {map[string]string{"TWIXT_SECRETS_KEYS": ""}, "TWIXT_SECRETS_KEYS"},
		"secrets key too short":         {map[string]string{"TWIXT_SECRETS_KEYS": "c2hvcnQ="}, "TWIXT_SECRETS_KEYS"},
		"unknown environment":           {map[string]string{"TWIXT_ENV": "staging"}, "TWIXT_ENV"},
		"proxies that are not a number": {map[string]string{"TWIXT_TRUSTED_PROXIES": "yes"}, "TWIXT_TRUSTED_PROXIES"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := load(t, production, tc.change)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error naming %s", err, tc.want)
			}
		})
	}
}

func TestEncryptedDatabaseURLs(t *testing.T) {
	for url, want := range map[string]bool{
		"postgres://u:p@h/db?sslmode=require":     true,
		"postgres://u:p@h/db?sslmode=verify-ca":   true,
		"postgres://u:p@h/db?sslmode=verify-full": true,
		"host=h user=u dbname=db sslmode=require": true,
		"postgres://u:p@h/db?sslmode=allow":       false,
		"postgres://u:p@h/db?sslmode=prefer":      false,
		"postgres://u:p@h/db?sslmode=disable":     false,
		"postgres://u:p@h/db":                     false,
		"not a url at all ://":                    false,
	} {
		if got := encrypted(url); got != want {
			t.Errorf("encrypted(%q) = %v, want %v", url, got, want)
		}
	}
}

func TestPaymentKeysMustMatchTheEnvironment(t *testing.T) {
	razorpay := func(keyID string, more ...string) map[string]string {
		m := map[string]string{"TWIXT_RAZORPAY_KEY_ID": keyID, "TWIXT_RAZORPAY_KEY_SECRET": "s", "TWIXT_RAZORPAY_WEBHOOK_SECRET": "w"}
		for i := 0; i+1 < len(more); i += 2 {
			m[more[i]] = more[i+1]
		}
		return m
	}
	development := map[string]string{"DATABASE_URL": "postgres://localhost/twixt"}
	for name, tc := range map[string]struct {
		base, change map[string]string
		want         string // part of the error, or empty if it must load
	}{
		"live key in production":        {production, razorpay("rzp_live_x"), ""},
		"test key in production":        {production, razorpay("rzp_test_x"), "rzp_live_"},
		"test key in development":       {development, razorpay("rzp_test_x", "TWIXT_RAZORPAY_API_URL", "http://localhost:1"), ""},
		"live key in development":       {development, razorpay("rzp_live_x"), "rzp_test_"},
		"no webhook secret":             {production, razorpay("rzp_live_x", "TWIXT_RAZORPAY_WEBHOOK_SECRET", ""), "set together"},
		"only a secret":                 {production, map[string]string{"TWIXT_RAZORPAY_KEY_SECRET": "s"}, "set together"},
		"another address in production": {production, razorpay("rzp_live_x", "TWIXT_RAZORPAY_API_URL", "http://localhost:1"), "TWIXT_RAZORPAY_API_URL"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := load(t, tc.base, tc.change)
			switch {
			case tc.want == "" && (err != nil || !cfg.Razorpay.Enabled()):
				t.Fatalf("enabled = %v, err = %v", cfg.Razorpay.Enabled(), err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestSignupCreditNeedsAnAmountAndACount(t *testing.T) {
	cfg, err := load(t, production, nil)
	if err != nil || cfg.SignupCreditMicros != 0 || cfg.SignupCreditSlots != 0 {
		t.Fatalf("with neither set: %d for %d, err = %v", cfg.SignupCreditMicros, cfg.SignupCreditSlots, err)
	}
	cfg, err = load(t, production, map[string]string{"TWIXT_SIGNUP_CREDIT": "50", "TWIXT_SIGNUP_CREDIT_SLOTS": "10"})
	if err != nil || cfg.SignupCreditMicros != 50_000_000 || cfg.SignupCreditSlots != 10 {
		t.Fatalf("with both set: %d for %d, err = %v", cfg.SignupCreditMicros, cfg.SignupCreditSlots, err)
	}
	for _, bad := range []map[string]string{
		{"TWIXT_SIGNUP_CREDIT": "50"},
		{"TWIXT_SIGNUP_CREDIT_SLOTS": "10"},
		{"TWIXT_SIGNUP_CREDIT": "0", "TWIXT_SIGNUP_CREDIT_SLOTS": "10"},
		{"TWIXT_SIGNUP_CREDIT": "50", "TWIXT_SIGNUP_CREDIT_SLOTS": "-1"},
		{"TWIXT_SIGNUP_CREDIT": "fifty", "TWIXT_SIGNUP_CREDIT_SLOTS": "10"},
	} {
		if _, err := load(t, production, bad); err == nil || !strings.Contains(err.Error(), "TWIXT_SIGNUP_CREDIT") {
			t.Errorf("%v: err = %v", bad, err)
		}
	}
}

func TestOperatorsAreAddresses(t *testing.T) {
	cfg, err := load(t, production, nil)
	if err != nil || len(cfg.Operators) != 0 {
		t.Fatalf("nobody is an operator unless named: %v, err = %v", cfg.Operators, err)
	}
	cfg, err = load(t, production, map[string]string{"TWIXT_OPERATORS": "Asha@Example.com, ravi@example.com"})
	if err != nil || !slices.Equal(cfg.Operators, []string{"asha@example.com", "ravi@example.com"}) {
		t.Fatalf("operators = %v, err = %v", cfg.Operators, err)
	}
	for _, bad := range []string{"asha", "asha@example.com,", "Asha <asha@example.com>", "*"} {
		if _, err := load(t, production, map[string]string{"TWIXT_OPERATORS": bad}); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestTheSESSendRateDefaultsToANewAccounts(t *testing.T) {
	cfg, err := load(t, production, nil)
	if err != nil || cfg.SESSendRate != 14 {
		t.Fatalf("send rate = %v, err = %v; want 14", cfg.SESSendRate, err)
	}
	cfg, err = load(t, production, map[string]string{"TWIXT_SES_SEND_RATE": "50"})
	if err != nil || cfg.SESSendRate != 50 {
		t.Fatalf("send rate = %v, err = %v; want 50", cfg.SESSendRate, err)
	}
	for _, bad := range []string{"fast", "0", "-1", "0.5", "100000"} {
		if _, err := load(t, production, map[string]string{"TWIXT_SES_SEND_RATE": bad}); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
