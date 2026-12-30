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

// ErrLiveUnavailable means this server has no live sending configured.
var ErrLiveUnavailable = errors.New("live mode unavailable")

var (
	// ErrProjectSuspended means the project's live sending has been
	// stopped, by a person or by the sending checks.
	ErrProjectSuspended = errors.New("project suspended")
	// ErrInsufficientBalance means the wallet cannot cover the message.
	ErrInsufficientBalance = errors.New("insufficient balance")
	// ErrSpendCapReached means the message would take today's live spend
	// over the project's daily limit.
	ErrSpendCapReached = errors.New("daily spend limit reached")
)
