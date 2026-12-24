package sealed

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func key(b byte) string {
	return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(string(b), KeySize)))
}

func mustKeys(t *testing.T, list string) Keys {
	t.Helper()
	k, err := ParseKeys(list)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSealThenOpen(t *testing.T) {
	k := mustKeys(t, key('a'))
	sealed, err := k.Seal("whsec_secret", "whe_1")
	if err != nil {
		t.Fatal(err)
	}
	if !IsSealed(sealed) || strings.Contains(sealed, "whsec_secret") {
		t.Fatalf("not sealed: %q", sealed)
	}
	got, err := k.Open(sealed, "whe_1")
	if err != nil || got != "whsec_secret" {
		t.Fatalf("Open = %q, %v", got, err)
	}
	again, _ := k.Seal("whsec_secret", "whe_1")
	if again == sealed {
		t.Fatal("sealing the same value twice gave the same text")
	}
}

func TestOpenRefusesWhatItShould(t *testing.T) {
	k := mustKeys(t, key('a'))
	sealed, _ := k.Seal("whsec_secret", "whe_1")
	last := sealed[len(sealed)-2]
	flipped := byte('A')
	if last == 'A' {
		flipped = 'B'
	}
	for name, tc := range map[string]struct {
		keys          Keys
		stored, bound string
	}{
		"bound to another row": {k, sealed, "whe_2"},
		"another key":          {mustKeys(t, key('b')), sealed, "whe_1"},
		"altered":              {k, sealed[:len(sealed)-2] + string(flipped) + sealed[len(sealed)-1:], "whe_1"},
		"cut short":            {k, sealed[:len(prefix)+12], "whe_1"},
		"plain text":           {k, "whsec_secret", "whe_1"},
		"empty":                {k, "", "whe_1"},
	} {
		if got, err := tc.keys.Open(tc.stored, tc.bound); !errors.Is(err, ErrCannotOpen) || got != "" {
			t.Errorf("%s: Open = %q, %v, want ErrCannotOpen", name, got, err)
		}
	}
}

// Rotation: the new key is listed first and seals; the old one stays
// listed and still opens what it sealed.
func TestRotation(t *testing.T) {
	old := mustKeys(t, key('a'))
	sealed, _ := old.Seal("whsec_secret", "whe_1")

	both := mustKeys(t, key('b')+", "+key('a'))
	if got, err := both.Open(sealed, "whe_1"); err != nil || got != "whsec_secret" {
		t.Fatalf("old value after rotation: %q, %v", got, err)
	}
	if both.Current(sealed) {
		t.Fatal("a value sealed with the old key is reported as current")
	}
	resealed, _ := both.Seal("whsec_secret", "whe_1")
	if !both.Current(resealed) {
		t.Fatal("a new value is not sealed with the first key")
	}
	if _, err := old.Open(resealed, "whe_1"); !errors.Is(err, ErrCannotOpen) {
		t.Fatal("the old key opened a value sealed with the new one")
	}
}

func TestParseKeysRejectsBadKeys(t *testing.T) {
	for _, bad := range []string{"", " , ", "not base64!", base64.StdEncoding.EncodeToString([]byte("too short")), key('a') + ",short"} {
		if _, err := ParseKeys(bad); err == nil {
			t.Errorf("ParseKeys(%q) succeeded", bad)
		}
	}
}
