package apikey

import (
	"bytes"
	"strings"
	"testing"
)

func TestGenerateProducesParseableKey(t *testing.T) {
	for _, mode := range []Mode{Test, Live} {
		k, err := Generate(mode)
		if err != nil {
			t.Fatalf("Generate(%s): %v", mode, err)
		}
		if !strings.HasPrefix(k.Plaintext, "sk_"+string(mode)+"_") {
			t.Errorf("key %q lacks the %s prefix", k.Plaintext, mode)
		}
		got, err := Parse(k.Plaintext)
		if err != nil || got != mode {
			t.Errorf("Parse = %q, %v; want %q", got, err, mode)
		}
		if !bytes.Equal(k.Hash, Hash(k.Plaintext)) {
			t.Error("stored hash does not match Hash(plaintext)")
		}
		if !strings.HasSuffix(k.Plaintext, k.LastFour) || len(k.LastFour) != 4 {
			t.Errorf("LastFour = %q", k.LastFour)
		}
	}
}

func TestGenerateIsUnique(t *testing.T) {
	a, _ := Generate(Test)
	b, _ := Generate(Test)
	if a.Plaintext == b.Plaintext {
		t.Fatal("two generated keys are identical")
	}
}

func TestGenerateRejectsUnknownMode(t *testing.T) {
	if _, err := Generate("staging"); err == nil {
		t.Fatal("expected an error for an unknown mode")
	}
}

func TestParseRejectsMalformedKeys(t *testing.T) {
	valid, _ := Generate(Test)
	cases := map[string]string{
		"empty":            "",
		"no prefix":        strings.TrimPrefix(valid.Plaintext, "sk_test_"),
		"unknown mode":     strings.Replace(valid.Plaintext, "sk_test_", "sk_prod_", 1),
		"too short":        valid.Plaintext[:len(valid.Plaintext)-1],
		"too long":         valid.Plaintext + "a",
		"illegal char":     valid.Plaintext[:len(valid.Plaintext)-1] + "-",
		"sql in secret":    "sk_test_' OR 1=1 --aaaaaaaaaaaaaaaaaaaaa",
		"uppercase prefix": strings.ToUpper(valid.Plaintext),
	}
	for name, in := range cases {
		if _, err := Parse(in); err == nil {
			t.Errorf("%s: Parse(%q) accepted a malformed key", name, in)
		}
	}
}
