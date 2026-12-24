// Package money renders ledger amounts for the API.
package money

import (
	"errors"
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

// ErrInvalidAmount means a string is not a plain decimal amount of rupees.
var ErrInvalidAmount = errors.New("money: not a decimal amount of rupees")

// ParseRupees reads a non-negative decimal amount of rupees, such as "0.05"
// or "500", into micro-rupees. It accepts at most six decimal places and no
// sign, exponent or separators, so nothing is ever rounded silently.
func ParseRupees(s string) (int64, error) {
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" || len(whole) > 12 || len(frac) > 6 || strings.HasSuffix(s, ".") {
		return 0, ErrInvalidAmount
	}
	digits := whole + frac + strings.Repeat("0", 6-len(frac))
	for _, c := range digits {
		if c < '0' || c > '9' {
			return 0, ErrInvalidAmount
		}
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return 0, ErrInvalidAmount
	}
	return n, nil
}
