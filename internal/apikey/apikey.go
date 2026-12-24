// Package apikey creates and recognises Twixt API keys.
//
// A key looks like sk_test_<32 base62 characters> or sk_live_<...>. The
// prefix is fixed so that secret scanners can find leaked keys and so a
// reader can tell test from live at a glance. Only the SHA-256 of a key is
// ever stored; the plaintext is shown once, at creation.
package apikey

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"math/big"
	"strings"
)

// Mode says whether a key acts on real messages and money.
type Mode string

const (
	// Test keys never send a real message and are never charged.
	Test Mode = "test"
	// Live keys send real messages and spend from the wallet.
	Live Mode = "live"
)

const (
	alphabet   = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	secretLen  = 32
	testPrefix = "sk_test_"
	livePrefix = "sk_live_"
)

// ErrMalformed means the string is not shaped like a Twixt API key.
var ErrMalformed = errors.New("apikey: malformed key")

// Key is a freshly generated key. Plaintext must be shown to the caller once
// and never stored or logged.
type Key struct {
	Plaintext string
	Hash      []byte
	LastFour  string
	Mode      Mode
}

// Generate returns a new random key for the given mode.
func Generate(mode Mode) (Key, error) {
	prefix, err := prefixFor(mode)
	if err != nil {
		return Key{}, err
	}
	secret, err := randomString(secretLen)
	if err != nil {
		return Key{}, err
	}
	plaintext := prefix + secret
	return Key{
		Plaintext: plaintext,
		Hash:      Hash(plaintext),
		LastFour:  secret[secretLen-4:],
		Mode:      mode,
	}, nil
}

// Parse checks the shape of a presented key and returns its mode. It does
// not say whether the key exists.
func Parse(plaintext string) (Mode, error) {
	var mode Mode
	var secret string
	switch {
	case strings.HasPrefix(plaintext, testPrefix):
		mode, secret = Test, plaintext[len(testPrefix):]
	case strings.HasPrefix(plaintext, livePrefix):
		mode, secret = Live, plaintext[len(livePrefix):]
	default:
		return "", ErrMalformed
	}
	if len(secret) != secretLen {
		return "", ErrMalformed
	}
	for i := 0; i < len(secret); i++ {
		if strings.IndexByte(alphabet, secret[i]) < 0 {
			return "", ErrMalformed
		}
	}
	return mode, nil
}

// Hash returns the value stored and looked up for a key.
func Hash(plaintext string) []byte {
	sum := sha256.Sum256([]byte(plaintext))
	return sum[:]
}

func prefixFor(mode Mode) (string, error) {
	switch mode {
	case Test:
		return testPrefix, nil
	case Live:
		return livePrefix, nil
	}
	return "", errors.New("apikey: unknown mode " + string(mode))
}

func randomString(n int) (string, error) {
	limit := big.NewInt(int64(len(alphabet)))
	out := make([]byte, n)
	for i := range out {
		v, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", err
		}
		out[i] = alphabet[v.Int64()]
	}
	return string(out), nil
}
