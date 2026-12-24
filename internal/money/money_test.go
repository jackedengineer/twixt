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

func TestParseRupees(t *testing.T) {
	for in, want := range map[string]int64{
		"0": 0, "0.05": 50_000, "500": 500_000_000, "1.5": 1_500_000, "0.000001": 1, "12.345678": 12_345_678,
	} {
		if got, err := ParseRupees(in); err != nil || got != want {
			t.Errorf("ParseRupees(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	// Nothing that would need rounding or guessing is accepted.
	for _, in := range []string{"", ".", "1.", ".5", "-1", "+1", "1e3", "1,000", "0.0000001", " 1", "1 ", "abc", "1.2.3", "9999999999999"} {
		if got, err := ParseRupees(in); err == nil {
			t.Errorf("ParseRupees(%q) = %d, want an error", in, got)
		}
	}
}
