package id

import "testing"

func TestNew(t *testing.T) {
	a, b := New("proj"), New("proj")
	if a == b {
		t.Fatal("two IDs are identical")
	}
	if !HasPrefix(a, "proj") {
		t.Errorf("HasPrefix(%q, proj) = false", a)
	}
	if HasPrefix(a, "org") || HasPrefix("proj_short", "proj") || HasPrefix("", "proj") {
		t.Error("HasPrefix accepted an ID of the wrong kind or length")
	}
}
