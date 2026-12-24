package verify

import (
	"time"

	"github.com/jackedengineer/twixt/internal/metadata"
	"github.com/jackedengineer/twixt/internal/money"
)

// WireAddress is a phone number, an email address, or both.
type WireAddress struct {
	PhoneNumber string `json:"phone_number,omitempty"`
	Email       string `json:"email,omitempty"`
}

// WireAttempt is one send attempt as the API returns it.
type WireAttempt struct {
	ID          string       `json:"id"`
	Object      string       `json:"object"`
	Channel     string       `json:"channel"`
	Status      string       `json:"status"`
	Reason      *string      `json:"reason"`
	Cost        money.Amount `json:"cost"`
	SentAt      *time.Time   `json:"sent_at"`
	DeliveredAt *time.Time   `json:"delivered_at"`
	CreatedAt   time.Time    `json:"created_at"`
}

// WireChecks counts code guesses.
type WireChecks struct {
	Failed    int32 `json:"failed"`
	Remaining int32 `json:"remaining"`
}

// Wire is a verification as the API returns it. Field order here is the
// order clients see.
type Wire struct {
	ID                string            `json:"id"`
	Object            string            `json:"object"`
	Mode              string            `json:"mode"`
	Status            string            `json:"status"`
	Reason            *string           `json:"reason"`
	To                WireAddress       `json:"to"`
	Channels          []string          `json:"channels"`
	CodeLength        int32             `json:"code_length"`
	VerifiedTo        *WireAddress      `json:"verified_to"`
	VerifiedChannel   *string           `json:"verified_channel"`
	Checks            WireChecks        `json:"checks"`
	Attempts          []WireAttempt     `json:"attempts"`
	Cost              money.Amount      `json:"cost"`
	Metadata          map[string]string `json:"metadata"`
	ResendAvailableAt *time.Time        `json:"resend_available_at"`
	ExpiresAt         time.Time         `json:"expires_at"`
	VerifiedAt        *time.Time        `json:"verified_at"`
	CreatedAt         time.Time         `json:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at"`
}

// ToWire renders a verification as the API returns it. The code is never
// part of it.
func ToWire(v Verification) Wire {
	out := Wire{
		ID: v.ID, Object: "verification", Mode: v.Mode, Status: v.Status, Reason: v.Reason,
		To:       WireAddress{PhoneNumber: deref(v.ToPhone), Email: deref(v.ToEmail)},
		Channels: v.Channels, CodeLength: v.CodeLength, VerifiedChannel: v.VerifiedChannel,
		Checks:            WireChecks{Failed: v.FailedChecks, Remaining: max(0, MaxFailedChecks-v.FailedChecks)},
		Attempts:          make([]WireAttempt, len(v.Attempts)),
		Metadata:          metadata.Decode(v.Metadata),
		ResendAvailableAt: v.ResendAvailableAt(),
		ExpiresAt:         v.ExpiresAt, VerifiedAt: v.VerifiedAt, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt,
	}
	if v.Status != StatusPending {
		out.Checks.Remaining = 0
	}
	// Name exactly the address that was proven, and nothing else.
	switch deref(v.VerifiedAddress) {
	case AddressPhone:
		out.VerifiedTo = &WireAddress{PhoneNumber: deref(v.ToPhone)}
	case AddressEmail:
		out.VerifiedTo = &WireAddress{Email: deref(v.ToEmail)}
	}
	var total int64
	for i, a := range v.Attempts {
		out.Attempts[i] = WireAttempt{
			ID: a.ID, Object: "verification_attempt", Channel: a.Channel, Status: a.Status, Reason: a.Reason,
			Cost: money.FromMicros(a.CostMicros), SentAt: a.SentAt, DeliveredAt: a.DeliveredAt, CreatedAt: a.CreatedAt,
		}
		total += a.CostMicros
	}
	out.Cost = money.FromMicros(total)
	return out
}
