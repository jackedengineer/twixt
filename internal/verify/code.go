package verify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"fmt"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/store"
)

// MinCodeSecretLength is the shortest secret accepted for deriving codes.
const MinCodeSecretLength = 32

// code returns the code a verification accepts for one of its addresses.
//
// A live code is not stored anywhere. It is derived from the verification's
// id, the address kind and a server secret, so the worker can compute it to
// send and the API can compute it to check, and a copy of the database
// reveals no code. Resending yields the same code, and the phone and the
// email get different ones, so a correct code says which address was
// proven.
func (o Options) code(v store.Verification, address string) string {
	if v.Mode != string(apikey.Live) {
		return TestCode(address, int(v.CodeLength))
	}
	return deriveCode(o.CodeSecret, v.ID, address, int(v.CodeLength))
}

func deriveCode(secret []byte, verificationID, address string, length int) string {
	mac := hmac.New(sha256.New, secret)
	// The separators keep ("ab", "c") and ("a", "bc") apart.
	mac.Write([]byte("twixt-verification-code\x00" + verificationID + "\x00" + address)) // never fails
	// 64 bits reduced to at most eight digits: the bias is below one part
	// in a hundred billion.
	n := binary.BigEndian.Uint64(mac.Sum(nil)) % pow10(length)
	return fmt.Sprintf("%0*d", length, n)
}

func pow10(n int) uint64 {
	p := uint64(1)
	for range n {
		p *= 10
	}
	return p
}
