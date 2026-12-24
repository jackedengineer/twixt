// Package metadata validates the key-value pairs customers attach to their
// own objects. Twixt stores and returns them and never interprets them.
package metadata

import (
	"encoding/json"

	"github.com/jackedengineer/twixt/internal/fault"
)

// Limits on a metadata object.
const (
	MaxPairs    = 20
	MaxKeyLen   = 40
	MaxValueLen = 500
)

// Encode validates m and returns it as JSON. A nil map encodes as {}.
func Encode(m map[string]string) ([]byte, *fault.Input) {
	if len(m) > MaxPairs {
		return nil, &fault.Input{Code: "parameter_invalid", Param: "metadata",
			Message: "metadata can hold at most 20 keys.", Suggestion: "Store larger records in your own database and put their id in metadata."}
	}
	for k, v := range m {
		if k == "" || len(k) > MaxKeyLen || len(v) > MaxValueLen {
			return nil, &fault.Input{Code: "parameter_invalid", Param: "metadata",
				Message: "metadata keys must be 1 to 40 characters and values at most 500.", Suggestion: "Shorten the key or value."}
		}
	}
	if m == nil {
		m = map[string]string{}
	}
	b, _ := json.Marshal(m) // a map of strings always encodes
	return b, nil
}

// Decode returns stored metadata as a map, never nil.
func Decode(b []byte) map[string]string {
	m := map[string]string{}
	_ = json.Unmarshal(b, &m) // written by Encode
	return m
}
