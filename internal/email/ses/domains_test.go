package ses_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"

	"github.com/jackedengineer/twixt/internal/domain"
	"github.com/jackedengineer/twixt/internal/email/ses"
)

// fakeIdentities answers the SES identity calls the way SES does.
type fakeIdentities struct {
	mu     sync.Mutex
	status map[string]string // DKIM status by identity
	calls  []string
}

func (f *fakeIdentities) domains(t *testing.T) *ses.Domains {
	t.Helper()
	fail := func(w http.ResponseWriter, status int, errType string) {
		w.Header().Set("X-Amzn-Errortype", errType)
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": "identity acme.example is unhappy"})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		const base = "/v2/email/identities"
		name := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, base), "/")
		f.calls = append(f.calls, r.Method+" "+name)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == base:
			var body struct {
				EmailIdentity         string
				DkimSigningAttributes struct{ NextSigningKeyLength string }
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.DkimSigningAttributes.NextSigningKeyLength != "RSA_2048_BIT" {
				t.Errorf("key length = %q", body.DkimSigningAttributes.NextSigningKeyLength)
			}
			if _, ok := f.status[body.EmailIdentity]; ok {
				fail(w, http.StatusBadRequest, "AlreadyExistsException")
				return
			}
			f.status[body.EmailIdentity] = "PENDING"
			_ = json.NewEncoder(w).Encode(map[string]any{"IdentityType": "DOMAIN", "DkimAttributes": map[string]any{"Status": "PENDING", "Tokens": []string{"tok1", "tok2", "tok3"}}})
		case r.Method == http.MethodGet && name != "":
			s, ok := f.status[name]
			if !ok {
				fail(w, http.StatusNotFound, "NotFoundException")
				return
			}
			if s == "THROTTLED" {
				fail(w, http.StatusTooManyRequests, "TooManyRequestsException")
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"IdentityType": "DOMAIN", "DkimAttributes": map[string]any{"Status": s}})
		case r.Method == http.MethodDelete && name != "":
			if _, ok := f.status[name]; !ok {
				fail(w, http.StatusNotFound, "NotFoundException")
				return
			}
			delete(f.status, name)
			_, _ = w.Write([]byte("{}"))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	return ses.NewDomainsFromConfig(aws.Config{
		Region:           "ap-south-1",
		Credentials:      credentials.NewStaticCredentialsProvider("test", "test", ""),
		BaseEndpoint:     aws.String(srv.URL),
		RetryMaxAttempts: 1,
	}, ses.Options{})
}

func TestProvisionReturnsTheDKIMRecords(t *testing.T) {
	f := &fakeIdentities{status: map[string]string{}}
	records, err := f.domains(t).Provision(context.Background(), "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.Record{
		{Type: "CNAME", Name: "tok1._domainkey.acme.example", Value: "tok1.dkim.amazonses.com"},
		{Type: "CNAME", Name: "tok2._domainkey.acme.example", Value: "tok2.dkim.amazonses.com"},
		{Type: "CNAME", Name: "tok3._domainkey.acme.example", Value: "tok3.dkim.amazonses.com"},
	}
	if len(records) != 3 || records[0] != want[0] || records[1] != want[1] || records[2] != want[2] {
		t.Fatalf("records = %+v", records)
	}
}

// An identity left by an earlier claim is replaced, so its records stop
// working for whoever published them.
func TestProvisionReplacesAnExistingIdentity(t *testing.T) {
	f := &fakeIdentities{status: map[string]string{"acme.example": "SUCCESS"}}
	if _, err := f.domains(t).Provision(context.Background(), "acme.example"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls, ", "); got != "POST , DELETE acme.example, POST " {
		t.Fatalf("calls = %s", got)
	}
	if f.status["acme.example"] != "PENDING" {
		t.Fatalf("status = %s", f.status["acme.example"])
	}
}

func TestCheckMapsTheDKIMStatus(t *testing.T) {
	f := &fakeIdentities{status: map[string]string{}}
	d := f.domains(t)
	for sesStatus, want := range map[string]string{
		"SUCCESS": domain.StatusVerified, "FAILED": domain.StatusFailed,
		"PENDING": domain.StatusPending, "NOT_STARTED": domain.StatusPending, "TEMPORARY_FAILURE": domain.StatusPending,
	} {
		f.status["acme.example"] = sesStatus
		if got, err := d.Check(context.Background(), "acme.example"); err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", sesStatus, got, err, want)
		}
	}
	// An identity that is gone can never verify.
	if got, err := d.Check(context.Background(), "gone.example"); err != nil || got != domain.StatusFailed {
		t.Errorf("missing identity: got %q, %v", got, err)
	}
	// An SES fault is an error, not a verdict, and does not quote the domain.
	f.status["acme.example"] = "THROTTLED"
	_, err := d.Check(context.Background(), "acme.example")
	if err == nil || strings.Contains(err.Error(), "acme") {
		t.Errorf("throttled: err = %v", err)
	}
}

func TestRemoveSucceedsWhenTheIdentityIsAlreadyGone(t *testing.T) {
	f := &fakeIdentities{status: map[string]string{"acme.example": "SUCCESS"}}
	d := f.domains(t)
	for range 2 {
		if err := d.Remove(context.Background(), "acme.example"); err != nil {
			t.Fatal(err)
		}
	}
}
