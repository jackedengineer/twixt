// Package id generates prefixed, random, URL-safe identifiers such as
// "proj_4k2m9x...". The prefix makes an ID recognisable in logs and lets the
// API reject an ID of the wrong kind early.
package id

import (
	"crypto/rand"
	"encoding/base32"
	"strings"
)

var encoding = base32.NewEncoding("0123456789abcdefghjkmnpqrstvwxyz").WithPadding(base32.NoPadding)

// New returns prefix + "_" + 24 random characters (120 bits).
func New(prefix string) string {
	var b [15]byte
	// crypto/rand.Read never returns an error on supported platforms; it
	// aborts the program if the system source fails.
	_, _ = rand.Read(b[:])
	return prefix + "_" + encoding.EncodeToString(b[:])
}

// HasPrefix reports whether s looks like an ID of the given kind.
func HasPrefix(s, prefix string) bool {
	return strings.HasPrefix(s, prefix+"_") && len(s) == len(prefix)+1+24
}
