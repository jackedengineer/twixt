// Package fault holds the errors a caller can fix, shared by every product
// so the HTTP layer maps them to the public error contract in one place.
package fault

import "errors"

// Input describes a request the caller got wrong. Param names the field,
// and Suggestion says what to do about it.
type Input struct {
	Code, Param, Message, Suggestion string
}

func (e *Input) Error() string { return e.Code + ": " + e.Message }

// ErrLiveUnavailable means live sending is not enabled yet.
var ErrLiveUnavailable = errors.New("live mode unavailable")
