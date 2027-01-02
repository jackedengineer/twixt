package ses_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"

	"github.com/jackedengineer/twixt/internal/email"
	"github.com/jackedengineer/twixt/internal/email/ses"
)

// fakeSES answers SendEmail the way SES does.
func fakeSES(t *testing.T, status int, errType, message string, got *map[string]any) *ses.Sender {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v2/email/outbound-emails" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
			t.Error("request is not signed")
		}
		raw, _ := io.ReadAll(r.Body)
		if got != nil {
			_ = json.Unmarshal(raw, got)
		}
		w.Header().Set("Content-Type", "application/json")
		if errType != "" {
			w.Header().Set("X-Amzn-Errortype", errType)
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"MessageId": "ses-message-1"})
	}))
	t.Cleanup(srv.Close)
	return ses.NewFromConfig(aws.Config{
		Region:           "ap-south-1",
		Credentials:      credentials.NewStaticCredentialsProvider("AKIDEXAMPLE", "example-secret", ""),
		BaseEndpoint:     aws.String(srv.URL),
		RetryMaxAttempts: 1,
	}, ses.Options{ConfigurationSet: "twixt-events"})
}

var message = email.Message{
	ID: "em_test", From: "Acme <login@acme.example>", To: []string{"asha@example.com"}, Cc: []string{"ravi@example.com"},
	ReplyTo: []string{"help@acme.example"}, Subject: "नमस्ते", HTML: "<p>Hello</p>", Text: "Hello",
	Headers: map[string]string{"X-Entity-Ref-ID": "order-42"},
}

func at(v any, path ...string) any {
	for _, p := range path {
		m, _ := v.(map[string]any)
		v = m[p]
	}
	return v
}

func TestSendBuildsTheRequestSESExpects(t *testing.T) {
	var got map[string]any
	id, err := fakeSES(t, 200, "", "", &got).Send(context.Background(), message)
	if err != nil || id != "ses-message-1" {
		t.Fatalf("Send = %q, %v", id, err)
	}
	for path, want := range map[string]any{
		"FromEmailAddress":              "Acme <login@acme.example>",
		"ConfigurationSetName":          "twixt-events",
		"Content.Simple.Subject.Data":   "नमस्ते",
		"Content.Simple.Body.Html.Data": "<p>Hello</p>",
		"Content.Simple.Body.Text.Data": "Hello",
	} {
		if v := at(got, strings.Split(path, ".")...); v != want {
			t.Errorf("%s = %v, want %v", path, v, want)
		}
	}
	if to := at(got, "Destination", "ToAddresses").([]any); len(to) != 1 || to[0] != "asha@example.com" {
		t.Errorf("to = %v", to)
	}
	if cc := at(got, "Destination", "CcAddresses").([]any); len(cc) != 1 || cc[0] != "ravi@example.com" {
		t.Errorf("cc = %v", cc)
	}
	tag := at(got, "EmailTags").([]any)[0].(map[string]any)
	if tag["Name"] != "twixt_email_id" || tag["Value"] != "em_test" {
		t.Errorf("tag = %v", tag)
	}
	header := at(got, "Content", "Simple", "Headers").([]any)[0].(map[string]any)
	if header["Name"] != "X-Entity-Ref-ID" || header["Value"] != "order-42" {
		t.Errorf("header = %v", header)
	}
}

func TestSESErrorsBecomeReasonsWithoutLeakingAddresses(t *testing.T) {
	const quoted = "Email address is not verified. The following identities failed the check: login@acme.example"
	for name, c := range map[string]struct {
		status        int
		errType, body string
		reason        string // "" means temporary
	}{
		"unverified sender": {400, "MessageRejected", quoted, email.ReasonSenderNotVerified},
		"unverified domain": {400, "MailFromDomainNotVerifiedException", "MAIL FROM domain of login@acme.example", email.ReasonSenderNotVerified},
		"rejected":          {400, "MessageRejected", "Message contains a virus, sent by login@acme.example", email.ReasonRejected},
		"bad request":       {400, "BadRequestException", "Illegal header for login@acme.example", email.ReasonRejected},
		"throttled":         {429, "TooManyRequestsException", "Rate exceeded for login@acme.example", ""},
		"sending paused":    {400, "SendingPausedException", "paused for login@acme.example", ""},
		"server error":      {500, "InternalFailure", "oops login@acme.example", ""},
	} {
		_, err := fakeSES(t, c.status, c.errType, c.body, nil).Send(context.Background(), message)
		if err == nil {
			t.Fatalf("%s: no error", name)
		}
		if strings.Contains(err.Error(), "@") {
			t.Errorf("%s: error quotes an address: %v", name, err)
		}
		var rejected *email.RejectedError
		switch {
		case c.reason == "" && errors.As(err, &rejected):
			t.Errorf("%s: treated as permanent (%s), want temporary", name, rejected.Reason)
		case c.reason != "" && (!errors.As(err, &rejected) || rejected.Reason != c.reason):
			t.Errorf("%s: err = %v, want rejection %s", name, err, c.reason)
		}
	}
}

func TestAnUnreachableProviderIsTemporary(t *testing.T) {
	s := ses.NewFromConfig(aws.Config{
		Region: "ap-south-1", Credentials: credentials.NewStaticCredentialsProvider("AKIDEXAMPLE", "example-secret", ""),
		BaseEndpoint: aws.String("http://127.0.0.1:1"), RetryMaxAttempts: 1,
	}, ses.Options{})
	_, err := s.Send(context.Background(), message)
	var rejected *email.RejectedError
	if err == nil || errors.As(err, &rejected) || strings.Contains(err.Error(), "@") {
		t.Fatalf("err = %v, want a temporary error with no address", err)
	}
}

// paced returns a Sender limited to perSecond and a count of what reached SES.
func paced(t *testing.T, perSecond float64) (*ses.Sender, *atomic.Int64) {
	t.Helper()
	var reached atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"MessageId": "ses-message-1"})
	}))
	t.Cleanup(srv.Close)
	return ses.NewFromConfig(aws.Config{
		Region:           "ap-south-1",
		Credentials:      credentials.NewStaticCredentialsProvider("AKIDEXAMPLE", "example-secret", ""),
		BaseEndpoint:     aws.String(srv.URL),
		RetryMaxAttempts: 1,
	}, ses.Options{SendRate: perSecond}), &reached
}

// Ten messages handed over at once, at 50 a second, cannot all have left
// before nine gaps of a fiftieth of a second have passed.
func TestSendsLeaveNoFasterThanTheSendRate(t *testing.T) {
	sender, reached := paced(t, 50)
	start := time.Now()
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if _, err := sender.Send(context.Background(), message); err != nil {
				t.Errorf("Send: %v", err)
			}
		})
	}
	wg.Wait()
	if took := time.Since(start); took < 9*20*time.Millisecond {
		t.Errorf("ten sends took %v, want at least 180ms at 50 a second", took)
	}
	if n := reached.Load(); n != 10 {
		t.Errorf("%d messages reached SES, want 10", n)
	}
}

// A message whose time runs out while it waits its turn is not sent: the
// caller has given up on it and will try again.
func TestASendThatRunsOutOfTimeWaitingIsNotSent(t *testing.T) {
	sender, reached := paced(t, 1)
	if _, err := sender.Send(context.Background(), message); err != nil {
		t.Fatalf("first Send: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := sender.Send(ctx, message)
	var rejected *email.RejectedError
	if err == nil || errors.As(err, &rejected) {
		t.Fatalf("Send = %v, want an error worth trying again", err)
	}
	if n := reached.Load(); n != 1 {
		t.Errorf("%d messages reached SES, want 1", n)
	}
}
