package ses_test

import (
	"context"
	"crypto/md5" //nolint:gosec // SQS's own body checksum, not a security use
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"

	"github.com/jackedengineer/twixt/internal/email"
	"github.com/jackedengineer/twixt/internal/email/ses"
)

const (
	bounceEvent = `{"eventType":"Bounce","mail":{"messageId":"m1","tags":{"twixt_email_id":["em_abc"],"ses:from-domain":["acme.example"]}},
		"bounce":{"bounceType":"Permanent","bounceSubType":"NoEmail","bouncedRecipients":[{"emailAddress":"Asha@Example.com","diagnosticCode":"smtp; 550 5.1.1 user unknown"}]}}`
	deliveryEvent  = `{"eventType":"Delivery","mail":{"tags":{"twixt_email_id":["em_abc"]}},"delivery":{"recipients":["asha@example.com","ravi@example.com"]}}`
	complaintEvent = `{"eventType":"Complaint","mail":{"tags":{"twixt_email_id":["em_abc"]}},"complaint":{"complaintFeedbackType":"abuse","complainedRecipients":[{"emailAddress":"asha@example.com"}]}}`
)

func TestParseEventReadsBouncesDeliveriesAndComplaints(t *testing.T) {
	r, ok := ses.ParseEvent([]byte(bounceEvent))
	if !ok || r.EmailID != "em_abc" || r.Type != email.EventBounced || !r.Permanent || r.BounceReason != email.BounceMailboxNotFound ||
		len(r.Recipients) != 1 || r.Recipients[0] != (email.Outcome{Address: "Asha@Example.com", SMTPResponse: "smtp; 550 5.1.1 user unknown"}) {
		t.Fatalf("bounce = %+v, %v", r, ok)
	}
	r, ok = ses.ParseEvent([]byte(deliveryEvent))
	if !ok || r.Type != email.EventDelivered || len(r.Recipients) != 2 || r.Recipients[1].Address != "ravi@example.com" {
		t.Fatalf("delivery = %+v, %v", r, ok)
	}
	r, ok = ses.ParseEvent([]byte(complaintEvent))
	if !ok || r.Type != email.EventComplained || r.ComplaintType != "abuse" || r.Recipients[0].Address != "asha@example.com" {
		t.Fatalf("complaint = %+v, %v", r, ok)
	}
	// The same event inside the envelope SNS wraps it in.
	wrapped, _ := json.Marshal(map[string]string{"Type": "Notification", "Message": deliveryEvent})
	if r, ok = ses.ParseEvent(wrapped); !ok || r.Type != email.EventDelivered {
		t.Fatalf("wrapped delivery = %+v, %v", r, ok)
	}
}

func TestParseEventClassifiesBounces(t *testing.T) {
	for _, tc := range []struct {
		typ, sub  string
		permanent bool
		reason    string
	}{
		{"Permanent", "General", true, email.BounceRejected},
		{"Permanent", "NoEmail", true, email.BounceMailboxNotFound},
		{"Permanent", "Suppressed", true, email.BounceSuppressed},
		{"Permanent", "OnAccountSuppressionList", true, email.BounceSuppressed},
		{"Transient", "General", false, email.BounceTemporary},
		{"Transient", "MailboxFull", false, email.BounceMailboxFull},
		{"Transient", "MessageTooLarge", false, email.BounceTooLarge},
		{"Transient", "ContentRejected", false, email.BounceContentRejected},
		{"Transient", "AttachmentRejected", false, email.BounceContentRejected},
		// Unsure means temporary: a working address is never suppressed on a guess.
		{"Undetermined", "Undetermined", false, email.BounceTemporary},
	} {
		body := `{"eventType":"Bounce","mail":{"tags":{"twixt_email_id":["em_abc"]}},"bounce":{"bounceType":"` + tc.typ + `","bounceSubType":"` + tc.sub + `","bouncedRecipients":[{"emailAddress":"a@example.com"}]}}`
		r, ok := ses.ParseEvent([]byte(body))
		if !ok || r.Permanent != tc.permanent || r.BounceReason != tc.reason {
			t.Errorf("%s/%s = permanent %v, %q", tc.typ, tc.sub, r.Permanent, r.BounceReason)
		}
	}
}

func TestParseEventRejectsWhatIsNotAReport(t *testing.T) {
	for name, body := range map[string]string{
		"not JSON":       "hello",
		"another event":  `{"eventType":"Open","mail":{"tags":{"twixt_email_id":["em_abc"]}}}`,
		"no Twixt id":    `{"eventType":"Delivery","mail":{"tags":{}},"delivery":{"recipients":["a@example.com"]}}`,
		"no recipients":  `{"eventType":"Delivery","mail":{"tags":{"twixt_email_id":["em_abc"]}},"delivery":{"recipients":[]}}`,
		"a subscription": `{"Type":"SubscriptionConfirmation","Message":"You have chosen to subscribe"}`,
	} {
		if r, ok := ses.ParseEvent([]byte(body)); ok {
			t.Errorf("%s was read as a report: %+v", name, r)
		}
	}
}

// fakeQueue answers the SQS calls Poll makes.
type fakeQueue struct {
	mu      sync.Mutex
	bodies  map[string]string // by receipt handle
	deleted []string
}

func (f *fakeQueue) events(t *testing.T) *ses.Events {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/x-amz-json-1.0")
		switch r.Header.Get("X-Amz-Target") {
		case "AmazonSQS.ReceiveMessage":
			msgs := []map[string]string{}
			for handle, body := range f.bodies {
				sum := md5.Sum([]byte(body)) //nolint:gosec // as above
				msgs = append(msgs, map[string]string{"MessageId": handle, "ReceiptHandle": handle, "Body": body, "MD5OfBody": hex.EncodeToString(sum[:])})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"Messages": msgs})
		case "AmazonSQS.DeleteMessage":
			var body struct{ ReceiptHandle string }
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.deleted = append(f.deleted, body.ReceiptHandle)
			delete(f.bodies, body.ReceiptHandle)
			_, _ = w.Write([]byte("{}"))
		default:
			t.Errorf("unexpected SQS call %q", r.Header.Get("X-Amz-Target"))
		}
	}))
	t.Cleanup(srv.Close)
	return ses.NewEventsFromConfig(aws.Config{
		Region:           "ap-south-1",
		Credentials:      credentials.NewStaticCredentialsProvider("AKIDEXAMPLE", "example-secret", ""),
		BaseEndpoint:     aws.String(srv.URL),
		RetryMaxAttempts: 1,
	}, srv.URL+"/000000000000/twixt-events")
}

func TestPollRemovesOnlyWhatWasHandled(t *testing.T) {
	f := &fakeQueue{bodies: map[string]string{
		"applied":   deliveryEvent,
		"not-ready": strings.Replace(deliveryEvent, "em_abc", "em_early", 1),
		"broken":    strings.Replace(deliveryEvent, "em_abc", "em_broken", 1),
		"junk":      "not a report",
	}}
	boom := errors.New("database is down")
	var mu sync.Mutex
	var seen []string
	n, err := f.events(t).Poll(context.Background(), func(_ context.Context, r email.Report) error {
		mu.Lock()
		seen = append(seen, r.EmailID)
		mu.Unlock()
		switch r.EmailID {
		case "em_early":
			return email.ErrNotReady
		case "em_broken":
			return boom
		}
		return nil
	})
	if n != 4 || len(seen) != 3 {
		t.Fatalf("read %d messages, handled %d reports", n, len(seen))
	}
	// A report that is merely early is not a fault; a real failure is.
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the handler's failure", err)
	}
	// Handled reports and junk leave the queue; the other two come back.
	if len(f.bodies) != 2 || f.bodies["not-ready"] == "" || f.bodies["broken"] == "" {
		t.Fatalf("left on the queue: %v; deleted: %v", f.bodies, f.deleted)
	}
}
