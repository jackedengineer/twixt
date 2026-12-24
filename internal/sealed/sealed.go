// Package sealed encrypts the few secrets Twixt must be able to read back,
// such as webhook signing secrets, before they are stored.
//
// Most secrets are stored only as a hash. A signing secret cannot be: the
// worker needs the original to sign each delivery. Sealing it means a copy
// of the database (a backup, a snapshot, a leaked dump) does not by itself
// let anyone forge deliveries to customers; the key lives in the
// environment, not in the database.
//
// A sealed value is text: "enc:v1:<key id>:<base64 of nonce and
// ciphertext>", AES-256-GCM. The key id says which key sealed it, so keys
// can be rotated: list the new key first and keep the old one until
// everything has been re-sealed.
package sealed

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const prefix = "enc:v1:"

// KeySize is the length of a key in bytes.
const KeySize = 32

// Keys seals with its first key and opens with any of them.
type Keys struct {
	current string
	byID    map[string]cipher.AEAD
}

// ParseKeys reads a comma-separated list of base64 keys of 32 bytes each,
// such as `openssl rand -base64 32` prints. The first seals new values.
func ParseKeys(list string) (Keys, error) {
	k := Keys{byID: map[string]cipher.AEAD{}}
	for _, raw := range strings.Split(list, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		key, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || len(key) != KeySize {
			return Keys{}, errors.New("each key must be 32 random bytes in base64")
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return Keys{}, err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return Keys{}, err
		}
		// The id names a key without revealing it.
		sum := sha256.Sum256(key)
		id := hex.EncodeToString(sum[:4])
		if k.current == "" {
			k.current = id
		}
		k.byID[id] = aead
	}
	if k.current == "" {
		return Keys{}, errors.New("no key given")
	}
	return k, nil
}

// IsSealed reports whether stored was produced by Seal.
func IsSealed(stored string) bool { return strings.HasPrefix(stored, prefix) }

// CurrentPrefix is how every value sealed with the key new values use
// begins. It names the key and reveals nothing about it.
func (k Keys) CurrentPrefix() string { return prefix + k.current + ":" }

// Current reports whether stored was sealed with the key new values use.
func (k Keys) Current(stored string) bool {
	return strings.HasPrefix(stored, k.CurrentPrefix())
}

// Seal encrypts plaintext. Bound names where the value lives, such as the
// id of its row; Open must be given the same, so a sealed value copied
// into another row does not open there.
func (k Keys) Seal(plaintext, bound string) (string, error) {
	aead, ok := k.byID[k.current]
	if !ok {
		return "", errors.New("sealed: no key")
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("sealed: nonce: %w", err)
	}
	box := aead.Seal(nonce, nonce, []byte(plaintext), []byte(bound))
	return prefix + k.current + ":" + base64.StdEncoding.EncodeToString(box), nil
}

// ErrCannotOpen means a value was not sealed with any known key, was
// altered, or is bound to something else. It never says which.
var ErrCannotOpen = errors.New("sealed: cannot open value")

// Open decrypts a value sealed with any of the keys.
func (k Keys) Open(stored, bound string) (string, error) {
	rest, ok := strings.CutPrefix(stored, prefix)
	if !ok {
		return "", ErrCannotOpen
	}
	id, body, ok := strings.Cut(rest, ":")
	aead, known := k.byID[id]
	if !ok || !known {
		return "", ErrCannotOpen
	}
	box, err := base64.StdEncoding.DecodeString(body)
	if err != nil || len(box) < aead.NonceSize() {
		return "", ErrCannotOpen
	}
	plain, err := aead.Open(nil, box[:aead.NonceSize()], box[aead.NonceSize():], []byte(bound))
	if err != nil {
		return "", ErrCannotOpen
	}
	return string(plain), nil
}
