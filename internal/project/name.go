// Package project holds the rules for a project's name, which reaches the
// people a customer verifies: it appears in every code emailed to them.
package project

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DefaultName is what a new user's first project is called. It means
// nothing to the person receiving a code, so it is never shown to them.
const DefaultName = "My first project"

const (
	// MaxNameLength keeps the name readable in a subject line.
	MaxNameLength = 40
	// maxDigits is enough for a year or a version, not for a phone number.
	maxDigits = 4
)

// Reasons a name is refused.
var (
	ErrNameLength  = errors.New("project: name is empty or too long")
	ErrNameContent = errors.New("project: name is not a plain name")
)

// CleanName returns name with its spacing tidied, or why it cannot be used.
//
// Codes are emailed from Twixt's own domain, so a name must not be able to
// carry a message of its own: no web or email address, which mail apps turn
// into a link, no phone number to call, and no invisible characters.
func CleanName(name string) (string, error) {
	if !utf8.ValidString(name) {
		return "", ErrNameContent
	}
	name = strings.Join(strings.Fields(name), " ")
	if n := utf8.RuneCountInString(name); n == 0 || n > MaxNameLength {
		return "", ErrNameLength
	}
	letters, digits := 0, 0
	var prev, beforePrev rune
	for _, r := range name {
		switch {
		case unicode.IsLetter(r):
			letters++
		case unicode.IsDigit(r):
			digits++
		case unicode.IsMark(r), strings.ContainsRune(" .,&'’+-!()", r):
		default:
			return "", ErrNameContent
		}
		// "acme.example" would become a link. "St. John" would not.
		if prev == '.' && alphanumeric(r) && alphanumeric(beforePrev) {
			return "", ErrNameContent
		}
		beforePrev, prev = prev, r
	}
	if letters == 0 || digits > maxDigits {
		return "", ErrNameContent
	}
	return name, nil
}

// PublicName is the name to show the people a project verifies, or "" when
// it has none fit to show: it was never named, or was named before these
// rules.
func PublicName(name string) string {
	clean, err := CleanName(name)
	if err != nil || strings.EqualFold(clean, DefaultName) {
		return ""
	}
	return clean
}

func alphanumeric(r rune) bool { return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) }
