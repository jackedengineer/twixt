package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/store"
)

// The worker asks the database what is due. An API server whose clock
// runs ahead of the database's must not make a new message wait.
func TestANewMessageIsDueWhateverTheServerClockSays(t *testing.T) {
	c := liveClient(t, 1)
	ctx, q := context.Background(), store.New(c.pool)
	ahead, body := time.Now().Add(time.Hour), "Hello"
	due := func(table, rowID string) (isDue, set bool) {
		t.Helper()
		err := c.pool.QueryRow(ctx, "SELECT COALESCE(next_attempt_at <= now(), false), next_attempt_at IS NOT NULL FROM "+table+" WHERE id = $1", rowID).Scan(&isDue, &set)
		if err != nil {
			t.Fatal(err)
		}
		return isDue, set
	}

	em := store.CreateEmailParams{
		ID: id.New("em"), ProjectID: c.proj.id, Mode: "live", Status: "queued", FromAddress: "a@acme.example",
		ToAddresses: []string{"b@example.com"}, Cc: []string{}, Bcc: []string{}, ReplyTo: []string{}, Subject: "Hi", TextBody: &body,
		Headers: []byte("{}"), Tags: []string{}, Metadata: []byte("{}"), NextAttemptAt: &ahead,
	}
	if _, err := q.CreateEmail(ctx, em); err != nil {
		t.Fatal(err)
	}
	if isDue, _ := due("emails", em.ID); !isDue {
		t.Fatal("an email queued by a server whose clock is ahead is not due")
	}
	// An email that is not queued for sending stays that way.
	em.ID, em.Mode, em.NextAttemptAt = id.New("em"), "test", nil
	if _, err := q.CreateEmail(ctx, em); err != nil {
		t.Fatal(err)
	}
	if _, set := due("emails", em.ID); set {
		t.Fatal("an email with no due time was given one")
	}

	v := c.create(emailTo(someone()))
	att := store.CreateVerificationAttemptParams{
		ID: id.New("att"), VerificationID: v.body["id"].(string), Channel: "email", Address: "email",
		Status: "queued", NextAttemptAt: &ahead,
	}
	if err := q.CreateVerificationAttempt(ctx, att); err != nil {
		t.Fatal(err)
	}
	if isDue, _ := due("verification_attempts", att.ID); !isDue {
		t.Fatal("a code queued by a server whose clock is ahead is not due")
	}
	c.exec("UPDATE verification_attempts SET next_attempt_at = NULL WHERE id = $1", att.ID)
}
