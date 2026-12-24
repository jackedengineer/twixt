package money

import "testing"

func TestFromMicros(t *testing.T) {
	for micros, want := range map[int64]string{
		0: "0.00", 250_000: "0.25", 25_000: "0.025", 1: "0.000001",
		1_000_000: "1.00", 1_500_000: "1.50", 123_456_789: "123.456789",
	} {
		if got := FromMicros(micros); got.Amount != want || got.Currency != "INR" {
			t.Errorf("FromMicros(%d) = %+v, want %s INR", micros, got, want)
		}
	}
}
