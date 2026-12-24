package email

import (
	"encoding/json"
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"strings"

	"github.com/jackedengineer/twixt/internal/fault"
	"github.com/jackedengineer/twixt/internal/metadata"
)

// Limits on one email.
const (
	MaxRecipients  = 50
	MaxSubjectLen  = 998 // the longest line SMTP allows
	MaxHeaders     = 20
	MaxHeaderValue = 998
	MaxTags        = 10
)

var (
	headerName = regexp.MustCompile(`^[A-Za-z0-9-]{1,100}$`)
	tagName    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,50}$`)
)

// reservedHeaders are set by Twixt or by dedicated fields. Letting a caller
// set them through `headers` would allow spoofing or break delivery.
var reservedHeaders = []string{
	"from", "to", "cc", "bcc", "reply-to", "subject", "sender", "date", "message-id",
	"return-path", "received", "mime-version", "content-type", "content-transfer-encoding",
	"dkim-signature", "arc-seal", "arc-message-signature", "arc-authentication-results",
}

type input struct {
	from string
	// fromDomain is the domain of the bare from address.
	fromDomain           string
	to, cc, bcc, replyTo []string
	// recipients are the bare addresses to deliver to, each once.
	recipients []string
	subject    string
	headers    []byte
	tags       []string
	metadata   []byte
}

func validate(p SendParams) (input, *fault.Input) {
	var in input
	var ierr *fault.Input

	if strings.TrimSpace(p.From) == "" {
		return in, &fault.Input{Code: "parameter_missing", Param: "from",
			Message: "from is required.", Suggestion: `Send for example "Acme <login@acme.example>".`}
	}
	var bareFrom string
	if in.from, bareFrom, ierr = parseAddress(p.From, "from"); ierr != nil {
		return in, ierr
	}
	in.fromDomain = bareFrom[strings.LastIndex(bareFrom, "@")+1:]

	if len(p.To) == 0 {
		return in, &fault.Input{Code: "parameter_missing", Param: "to",
			Message: "to needs at least one recipient.", Suggestion: `Send an address, or an array of up to 50.`}
	}
	lists := []struct {
		name string
		src  []string
		dst  *[]string
		send bool
	}{{"to", p.To, &in.to, true}, {"cc", p.Cc, &in.cc, true}, {"bcc", p.Bcc, &in.bcc, true}, {"reply_to", p.ReplyTo, &in.replyTo, false}}
	for _, l := range lists {
		*l.dst = make([]string, 0, len(l.src))
		for i, raw := range l.src {
			formatted, bare, aerr := parseAddress(raw, fmt.Sprintf("%s[%d]", l.name, i))
			if aerr != nil {
				return in, aerr
			}
			*l.dst = append(*l.dst, formatted)
			if l.send && !slices.Contains(in.recipients, bare) {
				in.recipients = append(in.recipients, bare)
			}
		}
	}
	if len(in.to)+len(in.cc)+len(in.bcc) > MaxRecipients {
		return in, &fault.Input{Code: "parameter_invalid", Param: "to",
			Message:    "An email can have at most 50 recipients across to, cc and bcc.",
			Suggestion: "Send separate emails. Transactional email is addressed to one person at a time."}
	}

	in.subject = strings.TrimSpace(p.Subject)
	switch {
	case in.subject == "":
		return in, &fault.Input{Code: "parameter_missing", Param: "subject",
			Message: "subject is required.", Suggestion: "Add a subject line."}
	case len(in.subject) > MaxSubjectLen || strings.ContainsAny(in.subject, "\r\n"):
		return in, &fault.Input{Code: "parameter_invalid", Param: "subject",
			Message: "subject must be a single line of at most 998 characters.", Suggestion: "Remove line breaks and shorten it."}
	}

	if p.HTML == "" && p.Text == "" {
		return in, &fault.Input{Code: "parameter_missing", Param: "html",
			Message: "An email needs a body.", Suggestion: "Send html, text, or both."}
	}

	if len(p.Headers) > MaxHeaders {
		return in, &fault.Input{Code: "parameter_invalid", Param: "headers",
			Message: "An email can carry at most 20 custom headers.", Suggestion: "Remove some headers."}
	}
	for name, value := range p.Headers {
		param := "headers." + name
		switch {
		case !headerName.MatchString(name):
			return in, &fault.Input{Code: "parameter_invalid", Param: "headers",
				Message: "A header name may contain only letters, digits and hyphens.", Suggestion: "Rename the header, for example X-Entity-Ref-ID."}
		case slices.Contains(reservedHeaders, strings.ToLower(name)):
			return in, &fault.Input{Code: "parameter_invalid", Param: param,
				Message:    "This header is set by Twixt or by its own field and cannot be overridden.",
				Suggestion: "Use the matching top-level field (from, to, cc, bcc, reply_to, subject), or remove the header."}
		// A line break in a value would let a caller inject further headers.
		case len(value) > MaxHeaderValue || strings.ContainsAny(value, "\r\n"):
			return in, &fault.Input{Code: "parameter_invalid", Param: param,
				Message: "A header value must be a single line of at most 998 characters.", Suggestion: "Remove line breaks and shorten it."}
		}
	}
	hdrs := p.Headers
	if hdrs == nil {
		hdrs = map[string]string{}
	}
	in.headers, _ = json.Marshal(hdrs) // a map of strings always encodes

	if len(p.Tags) > MaxTags {
		return in, &fault.Input{Code: "parameter_invalid", Param: "tags",
			Message: "An email can have at most 10 tags.", Suggestion: "Remove some tags."}
	}
	in.tags = make([]string, 0, len(p.Tags))
	for i, tag := range p.Tags {
		if !tagName.MatchString(tag) || slices.Contains(in.tags, tag) {
			return in, &fault.Input{Code: "parameter_invalid", Param: fmt.Sprintf("tags[%d]", i),
				Message:    "A tag is 1 to 50 letters, digits, hyphens or underscores, and may appear once.",
				Suggestion: "Use a short label such as password_reset."}
		}
		in.tags = append(in.tags, tag)
	}

	if in.metadata, ierr = metadata.Encode(p.Metadata); ierr != nil {
		return in, ierr
	}
	return in, nil
}

// parseAddress accepts "asha@example.com" or "Asha <asha@example.com>". It
// returns the address as it will be stored and the bare, lower-cased
// address used for delivery.
func parseAddress(raw, param string) (formatted, bare string, ierr *fault.Input) {
	invalid := &fault.Input{Code: "invalid_email", Param: param,
		Message:    "This is not a valid email address.",
		Suggestion: `Use "asha@example.com" or "Asha <asha@example.com>".`}
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 320 || strings.ContainsAny(raw, "\r\n") {
		return "", "", invalid
	}
	a, err := mail.ParseAddress(raw)
	if err != nil {
		return "", "", invalid
	}
	bare = strings.ToLower(a.Address)
	at := strings.LastIndex(bare, "@")
	if len(bare) > 254 || !strings.Contains(bare[at+1:], ".") {
		return "", "", invalid
	}
	if a.Name == "" {
		return bare, bare, nil
	}
	return (&mail.Address{Name: a.Name, Address: bare}).String(), bare, nil
}
