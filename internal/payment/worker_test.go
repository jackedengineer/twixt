package payment

import (
	"testing"
	"time"
)

func TestChecksSpreadOut(t *testing.T) {
	for _, tc := range []struct {
		name string
		next func(int32) time.Duration
		n    int32
		want time.Duration
	}{
		{"new top-up", nextTopUpCheck, 0, 2 * time.Minute},
		{"top-up checked once", nextTopUpCheck, 1, 5 * time.Minute},
		{"top-up checked often", nextTopUpCheck, 1000, 6 * time.Hour},
		{"refund just sent", nextRefundCheck, 1, time.Minute},
		{"refund checked twice", nextRefundCheck, 2, 5 * time.Minute},
		{"refund checked often", nextRefundCheck, 1000, 6 * time.Hour},
	} {
		if got := tc.next(tc.n); got != tc.want {
			t.Errorf("%s: next check in %v, want %v", tc.name, got, tc.want)
		}
	}
}
