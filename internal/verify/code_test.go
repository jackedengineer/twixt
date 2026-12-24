package verify

import (
	"strings"
	"testing"
)

func TestLiveCodesAreStableDistinctAndTheRightLength(t *testing.T) {
	secret := []byte("a-test-secret-that-is-long-enough-000")
	for length := MinCodeLength; length <= MaxCodeLength; length++ {
		code := deriveCode(secret, "ver_1", AddressEmail, length)
		if len(code) != length || strings.Trim(code, "0123456789") != "" {
			t.Fatalf("code %q is not %d digits", code, length)
		}
		// The same inputs always give the same code: a resend repeats it,
		// and the API and the worker agree without storing it.
		if again := deriveCode(secret, "ver_1", AddressEmail, length); again != code {
			t.Fatalf("code changed: %q then %q", code, again)
		}
	}
	base := deriveCode(secret, "ver_1", AddressEmail, 8)
	for name, other := range map[string]string{
		"another verification": deriveCode(secret, "ver_2", AddressEmail, 8),
		"the other address":    deriveCode(secret, "ver_1", AddressPhone, 8),
		"another secret":       deriveCode([]byte("a-different-secret-that-is-long-enough"), "ver_1", AddressEmail, 8),
	} {
		if other == base {
			t.Errorf("%s has the same code", name)
		}
	}
}

// Codes must be spread evenly, including ones with leading zeros.
func TestLiveCodesCoverTheWholeRange(t *testing.T) {
	secret := []byte("a-test-secret-that-is-long-enough-000")
	firstDigit := map[byte]int{}
	const n = 20000
	for i := range n {
		code := deriveCode(secret, "ver_"+string(rune('a'+i%26))+strings.Repeat("x", i/26), AddressEmail, 6)
		firstDigit[code[0]]++
	}
	for d := byte('0'); d <= '9'; d++ {
		if got := firstDigit[d]; got < n/10*8/10 || got > n/10*12/10 {
			t.Errorf("first digit %c appears %d times in %d codes, want about %d", d, got, n, n/10)
		}
	}
}
