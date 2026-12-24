package verify

import (
	"crypto/sha256"
	"net/mail"
	"strings"

	"github.com/nyaruka/phonenumbers"
)

// Channels a code can be sent on.
const (
	ChannelSMS      = "sms"
	ChannelWhatsApp = "whatsapp"
	ChannelEmail    = "email"
)

// The two kinds of address a verification can prove.
const (
	AddressPhone = "phone"
	AddressEmail = "email"
)

// addressOf says which address a channel delivers to.
func addressOf(channel string) string {
	if channel == ChannelEmail {
		return AddressEmail
	}
	return AddressPhone
}

// normalizePhone returns the number in E.164 and its ISO country code.
func normalizePhone(raw string) (e164, country string, err *InputError) {
	raw = strings.TrimSpace(raw)
	if m, ok := magicPhones[raw]; ok {
		return raw, m.country, nil
	}
	invalid := &InputError{
		Code:       "invalid_phone_number",
		Param:      "to.phone_number",
		Message:    "The phone number is not a valid number.",
		Suggestion: "Send the number in E.164 format: a plus sign, the country code, then the number, for example +919876543210.",
	}
	if !strings.HasPrefix(raw, "+") {
		return "", "", invalid
	}
	n, perr := phonenumbers.Parse(raw, "")
	if perr != nil || !phonenumbers.IsValidNumber(n) {
		return "", "", invalid
	}
	return phonenumbers.Format(n, phonenumbers.E164), phonenumbers.GetRegionCodeForNumber(n), nil
}

func normalizeEmail(raw string) (string, *InputError) {
	email := strings.ToLower(strings.TrimSpace(raw))
	addr, perr := mail.ParseAddress(email)
	if perr != nil || addr.Name != "" || addr.Address != email || len(email) > 254 || !strings.Contains(email[strings.LastIndex(email, "@")+1:], ".") {
		return "", &InputError{
			Code:       "invalid_email",
			Param:      "to.email",
			Message:    "The email address is not valid.",
			Suggestion: "Send a plain address such as asha@example.com, without a display name.",
		}
	}
	return email, nil
}

// recipientKey identifies who is being verified. The phone number wins when
// both are given, so varying the email cannot open a second verification,
// and with it a second set of guesses, for the same phone.
func recipientKey(phone, email string) []byte {
	primary := "phone:" + phone
	if phone == "" {
		primary = "email:" + email
	}
	sum := sha256.Sum256([]byte(primary))
	return sum[:]
}
