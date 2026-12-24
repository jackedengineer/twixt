package email

import (
	"encoding/json"
	"time"

	"github.com/jackedengineer/twixt/internal/metadata"
	"github.com/jackedengineer/twixt/internal/money"
)

// WireEvent is one timeline event as the API returns it.
type WireEvent struct {
	ID         string     `json:"id"`
	Object     string     `json:"object"`
	Type       string     `json:"type"`
	Recipient  *string    `json:"recipient"`
	Bounce     *Bounce    `json:"bounce,omitempty"`
	Complaint  *Complaint `json:"complaint,omitempty"`
	Failure    *Failure   `json:"failure,omitempty"`
	OccurredAt time.Time  `json:"occurred_at"`
}

// Wire is an email as the API returns it.
type Wire struct {
	ID        string            `json:"id"`
	Object    string            `json:"object"`
	Mode      string            `json:"mode"`
	Status    string            `json:"status"`
	From      string            `json:"from"`
	To        []string          `json:"to"`
	Cc        []string          `json:"cc"`
	Bcc       []string          `json:"bcc"`
	ReplyTo   []string          `json:"reply_to"`
	Subject   string            `json:"subject"`
	Cost      money.Amount      `json:"cost"`
	Tags      []string          `json:"tags"`
	Metadata  map[string]string `json:"metadata"`
	Events    []WireEvent       `json:"events"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

// ToWire renders an email as the API returns it. The body is not part of
// it.
func ToWire(e Email) Wire {
	out := Wire{
		ID: e.ID, Object: "email", Mode: e.Mode, Status: e.Status,
		From: e.FromAddress, To: e.ToAddresses, Cc: e.Cc, Bcc: e.Bcc, ReplyTo: e.ReplyTo,
		Subject: e.Subject, Cost: money.FromMicros(e.CostMicros), Tags: e.Tags, Metadata: metadata.Decode(e.Metadata),
		Events:    make([]WireEvent, len(e.Events)),
		CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
	for i, ev := range e.Events {
		j := WireEvent{ID: ev.ID, Object: "email_event", Type: ev.Type, Recipient: ev.Recipient, OccurredAt: ev.OccurredAt}
		if len(ev.Detail) > 0 {
			var d Detail
			_ = json.Unmarshal(ev.Detail, &d) // written by the email package
			j.Bounce, j.Complaint, j.Failure = d.Bounce, d.Complaint, d.Failure
		}
		out.Events[i] = j
	}
	return out
}
