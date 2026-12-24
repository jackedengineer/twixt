// Package httpx holds the HTTP conventions every Twixt endpoint shares: the
// error body, JSON encoding, request IDs and baseline middleware.
package httpx

import (
	"encoding/json"
	"net/http"
)

// DocsBaseURL is where error codes are documented.
const DocsBaseURL = "https://twixt.in/docs/errors/"

// Error types. A client branches on Type for broad handling and on Code for
// a specific case. Both are part of the public contract: add, never rename.
const (
	TypeInvalidRequest = "invalid_request_error"
	TypeAuthentication = "authentication_error"
	TypeNotFound       = "not_found_error"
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
