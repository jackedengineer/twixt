package guard_test

import (
	"testing"

	"github.com/jackedengineer/twixt/internal/guard"
)

func TestVerdict(t *testing.T) {
	for _, tc := range []struct {
		name string
		r    guard.Record
		want string
	}{
		{"nothing sent", guard.Record{}, ""},
		{"a few typos in a small project", guard.Record{Sent: 40, Bounced: 4}, ""},
		{"many bounces, but a small share", guard.Record{Sent: 1000, Bounced: 49}, ""},
		{"bounces at the limit", guard.Record{Sent: 100, Bounced: 5}, "bounces"},
		{"every email bounced", guard.Record{Sent: 5, Bounced: 5}, "bounces"},
		{"two complaints", guard.Record{Sent: 10, Complained: 2}, ""},
		{"complaints at the limit", guard.Record{Sent: 600, Complained: 3}, "complaints"},
		{"complaints, but a small share", guard.Record{Sent: 601, Complained: 3}, ""},
		{"complaints outrank bounces", guard.Record{Sent: 10, Bounced: 10, Complained: 3}, "complaints"},
		{"a bounce with no record of the send", guard.Record{Bounced: 5}, "bounces"},
		{"a quiet project nobody signs in to", guard.Record{Codes: 49}, ""},
		{"codes nobody enters", guard.Record{Sent: 50, Codes: 50, CodesUsed: 4}, "unused_codes"},
		{"one code in ten entered", guard.Record{Sent: 50, Codes: 50, CodesUsed: 5}, ""},
	} {
		if got := guard.DefaultRules.Verdict(tc.r); got != tc.want {
			t.Errorf("%s: verdict = %q, want %q", tc.name, got, tc.want)
		}
	}
}
