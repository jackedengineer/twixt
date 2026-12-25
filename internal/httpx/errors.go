// Package httpx holds the HTTP conventions every Twixt endpoint shares: the
// error body, JSON encoding, request IDs and baseline middleware.
package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// DocsBaseURL is where error codes are documented.
const DocsBaseURL = "https://twixt.jacked.dev/docs/errors/"

// Error types. A client branches on Type for broad handling and on Code for
// a specific case. Both are part of the public contract: add, never rename.
const (
	TypeInvalidRequest = "invalid_request_error"
	TypeAuthentication = "authentication_error"
	TypeNotFound       = "not_found_error"
	TypePermission     = "permission_error"
	TypePayment        = "payment_error"
	TypeConflict       = "conflict_error"
	TypeRateLimit      = "rate_limit_error"
	TypeIdempotency    = "idempotency_error"
	TypeAPI            = "api_error"
)

// Error is the single error shape returned by the API. Suggestion tells the
// caller, human or agent, what to do next.
type Error struct {
	Status     int    `json:"-"`
	Type       string `json:"type"`
	Code       string `json:"code"`
	Message    string `json:"message"`
	Param      string `json:"param,omitempty"`
	Suggestion string `json:"suggestion,omitempty"`
	DocURL     string `json:"doc_url"`
	RequestID  string `json:"request_id"`
}

type errorEnvelope struct {
	Error Error `json:"error"`
}

// WriteError sends e as the response. DocURL and RequestID are filled in.
func WriteError(w http.ResponseWriter, r *http.Request, e Error) {
	e.DocURL = DocsBaseURL + e.Code
	e.RequestID = RequestID(r.Context())
	WriteJSON(w, e.Status, errorEnvelope{Error: e})
}

// WriteJSON encodes v as the response body.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	// The status line is already sent; an encode failure here means the
	// client went away, which the access log records.
	_ = json.NewEncoder(w).Encode(v)
}

// Errors shared by more than one package.
var (
	ErrInternal = Error{
		Status:     http.StatusInternalServerError,
		Type:       TypeAPI,
		Code:       "internal_error",
		Message:    "Something went wrong on our side.",
		Suggestion: "Retry the request. If it keeps failing, contact support with the request_id.",
	}
	ErrBodyTooLarge = Error{
		Status:     http.StatusRequestEntityTooLarge,
		Type:       TypeInvalidRequest,
		Code:       "request_too_large",
		Message:    "The request body is larger than this endpoint accepts.",
		Suggestion: "Send a smaller body. The limit is 1 MB.",
	}
	ErrNotFound = Error{
		Status:     http.StatusNotFound,
		Type:       TypeNotFound,
		Code:       "route_not_found",
		Message:    "No API route matches this method and path.",
		Suggestion: "Check the path and HTTP method against the API reference.",
	}
	ErrMethodNotAllowed = Error{
		Status:     http.StatusMethodNotAllowed,
		Type:       TypeInvalidRequest,
		Code:       "method_not_allowed",
		Message:    "This path does not support this HTTP method.",
		Suggestion: "Check the HTTP method against the API reference.",
	}
)

// DecodeJSON reads a JSON object from the request body into dst. Unknown
// fields are rejected rather than ignored: a misspelled parameter that is
// silently dropped is far harder to debug than one that is refused. It
// writes the error response itself and reports whether decoding succeeded.
// An empty body is treated as an empty object.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	if errors.Is(err, io.EOF) {
		return true
	}
	if err == nil {
		if dec.More() {
			err = errors.New("trailing data")
		} else {
			return true
		}
	}

	var tooLarge *http.MaxBytesError
	var typeErr *json.UnmarshalTypeError
	e := Error{
		Status:     http.StatusBadRequest,
		Type:       TypeInvalidRequest,
		Code:       "invalid_json",
		Message:    "The request body is not valid JSON.",
		Suggestion: "Send a single JSON object with the header Content-Type: application/json.",
	}
	switch {
	case errors.As(err, &tooLarge):
		e = ErrBodyTooLarge
	case errors.As(err, &typeErr):
		e.Code, e.Param = "parameter_invalid", typeErr.Field
		e.Message = "A parameter has the wrong type: expected " + typeErr.Type.String() + "."
		e.Suggestion = "Check the parameter's type against the API reference."
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		e.Code = "parameter_unknown"
		e.Param = strings.Trim(strings.TrimPrefix(err.Error(), "json: unknown field "), `"`)
		e.Message = "The request contains a parameter this endpoint does not accept."
		e.Suggestion = "Remove it or check its spelling against the API reference."
	}
	WriteError(w, r, e)
	return false
}
