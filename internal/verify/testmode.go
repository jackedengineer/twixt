package verify

import "github.com/jackedengineer/twixt/internal/store"

// Test mode never sends a message and never charges. Every number and
// address behaves as if delivery succeeded on the first channel, except the
// magic ones below, which let an integration rehearse the unhappy paths.
// The magic phone numbers are not valid Indian numbers, so they can never
// belong to a real person.
const (
	// TestPhoneSMSUndeliverable fails on SMS, so the next channel is tried.
	TestPhoneSMSUndeliverable = "+910000000001"
	// TestPhoneNotOnWhatsApp has no WhatsApp account, so WhatsApp is skipped.
	TestPhoneNotOnWhatsApp = "+910000000002"
	// TestPhoneBlocked is refused as suspected fraud; nothing is sent.
	TestPhoneBlocked = "+910000000003"
	// TestEmailUndeliverable bounces.
	TestEmailUndeliverable = "undeliverable@twixt.test"
)

type magicPhone struct{ country string }

var magicPhones = map[string]magicPhone{
	TestPhoneSMSUndeliverable: {"IN"},
	TestPhoneNotOnWhatsApp:    {"IN"},
	TestPhoneBlocked:          {"IN"},
}

// Attempt statuses.
const (
	attemptQueued      = "queued"
	attemptSent        = "sent"
	attemptDelivered   = "delivered"
	attemptUndelivered = "undelivered"
	attemptSkipped     = "skipped"
)

// Reasons an attempt gives for what became of its message. They are part of
// the public contract: add, never rename.
const (
	reasonBounced            = "bounced"
	reasonBouncedTemporarily = "bounced_temporarily"
	reasonComplained         = "complained"
	reasonSuppressed         = "recipient_suppressed"
)

// simulate decides what happens to one message in test mode.
func simulate(v store.Verification, channel string) (status, reason string) {
	phone, email := deref(v.ToPhone), deref(v.ToEmail)
	switch {
	case channel == ChannelSMS && phone == TestPhoneSMSUndeliverable:
		return attemptUndelivered, "undeliverable"
	case channel == ChannelWhatsApp && phone == TestPhoneNotOnWhatsApp:
		return attemptSkipped, "recipient_not_on_channel"
	case channel == ChannelEmail && email == TestEmailUndeliverable:
		return attemptUndelivered, reasonBounced
	}
	return attemptDelivered, ""
}

// TestCode is the code a test-mode verification accepts. It differs by
// address so an integration can see which one was proven: codes sent to the
// phone count up, codes sent to the email count down.
func TestCode(address string, length int) string {
	if address == AddressEmail {
		return "87654321"[:length]
	}
	return "12345678"[:length]
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
