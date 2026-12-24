// Package money renders ledger amounts for the API.
package money

import (
	"strconv"
	"strings"
)

// Amount is how money appears in API responses. The value is a decimal
// string: prices can be fractions of a paisa, which a minor-unit integer
// cannot express, and a JSON number would invite floating-point arithmetic.
type Amount struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

// FromMicros renders micro-rupees, keeping at least two decimal places.
func FromMicros(micros int64) Amount {
	frac := strconv.FormatInt(micros%1_000_000, 10)
	s := strconv.FormatInt(micros/1_000_000, 10) + "." + strings.Repeat("0", 6-len(frac)) + frac
	for strings.HasSuffix(s, "0") && len(s)-strings.IndexByte(s, '.') > 3 {
		s = s[:len(s)-1]
	}
	return Amount{Amount: s, Currency: "INR"}
}
