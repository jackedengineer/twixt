// Package idempotency makes retried write requests safe.
//
// A client sends the same Idempotency-Key header on every retry of one
// intent. The first request claims the key and runs; its response is stored
// and replayed for any later request with the same key and the same body.
// A request that arrives while the first is still running gets 409, never a
// second execution. The same key with a different body gets 422.
//
// Only a request that was carried out is remembered. An error response,
// 4xx or 5xx, is not stored: the key is released, and the same key runs the
// request afresh. That is only safe because handlers commit their effects
// in a single database transaction, so an error means nothing was applied.
//
// Releasing on a 4xx matters because most refusals depend on something the
// caller can change: an empty wallet, a project not yet approved, a limit
// that resets. A caller told to retry with the same key must not be handed
// yesterday's refusal after putting it right.
package idempotency

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/store"
)

const (
	// Header is the request header that carries the key.
	Header = "Idempotency-Key"
	// ReplayedHeader marks a response served from a stored result.
	ReplayedHeader = "Idempotent-Replayed"

	maxKeyLen = 255
	// TTL is how long a key is remembered. It must outlive every retry path
	// a client can reasonably have.
	TTL = 24 * time.Hour
	// StaleAfter is how long a claim may sit in progress before an identical
	// retry may take it over. It must exceed the server's write timeout.
	StaleAfter = 2 * time.Minute
)

// Store is the part of the database this package needs.
type Store interface {
	ClaimIdempotencyKey(ctx context.Context, arg store.ClaimIdempotencyKeyParams) (time.Time, error)
	GetIdempotencyKey(ctx context.Context, arg store.GetIdempotencyKeyParams) (store.GetIdempotencyKeyRow, error)
	CompleteIdempotencyKey(ctx context.Context, arg store.CompleteIdempotencyKeyParams) error
	ReleaseIdempotencyKey(ctx context.Context, arg store.ReleaseIdempotencyKeyParams) error
}

var (
	errInvalidKey = httpx.Error{
		Status:     http.StatusBadRequest,
		Type:       httpx.TypeInvalidRequest,
		Code:       "invalid_idempotency_key",
		Message:    "The Idempotency-Key header must be 1 to 255 printable ASCII characters.",
		Param:      Header,
		Suggestion: "Use a UUID generated once per operation and reused on every retry of it.",
	}
	errReused = httpx.Error{
		Status:     http.StatusUnprocessableEntity,
		Type:       httpx.TypeIdempotency,
		Code:       "idempotency_key_reused",
		Message:    "This Idempotency-Key was already used with a different request.",
		Param:      Header,
		Suggestion: "Generate a new key for a new operation. Reuse a key only to retry the exact same request.",
	}
	errInProgress = httpx.Error{
		Status:     http.StatusConflict,
		Type:       httpx.TypeIdempotency,
		Code:       "idempotency_request_in_progress",
		Message:    "A request with this Idempotency-Key is still being processed.",
		Param:      Header,
		Suggestion: "Wait a moment and retry with the same key; you will receive the original response.",
	}
)

// Middleware applies idempotency to POST requests that carry the header.
// It must run after authentication.
func Middleware(s Store, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.Header.Get(Header)
			if r.Method != http.MethodPost || (key == "" && len(r.Header.Values(Header)) == 0) {
				next.ServeHTTP(w, r)
				return
			}
			if !validKey(key) {
				httpx.WriteError(w, r, errInvalidKey)
				return
			}
			p, ok := auth.From(r.Context())
			if !ok {
				httpx.WriteError(w, r, httpx.ErrInternal)
				return
			}

			body, err := io.ReadAll(r.Body)
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					httpx.WriteError(w, r, httpx.ErrBodyTooLarge)
					return
				}
				// The client went away mid-body; there is no one to answer.
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			hash := requestHash(r.Method, r.URL.Path, body)

			lockedAt, err := s.ClaimIdempotencyKey(r.Context(), store.ClaimIdempotencyKeyParams{
				ProjectID:   p.ProjectID,
				Mode:        string(p.Mode),
				Key:         key,
				RequestHash: hash,
				Ttl:         interval(TTL),
				StaleAfter:  interval(StaleAfter),
			})
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				answerDuplicate(w, r, s, log, p, key, hash)
				return
			case err != nil:
				fail(w, r, log, "claim idempotency key", err)
				return
			}

			rec := &recorder{ResponseWriter: w, status: http.StatusOK}
			finished := false
			// Runs even if the handler panics, so a crashed request never
			// leaves the key stuck in progress. The client's context may
			// already be cancelled, so the bookkeeping must not inherit it.
			defer func() {
				ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
				defer cancel()
				if !finished || rec.status >= http.StatusBadRequest {
					if err := s.ReleaseIdempotencyKey(ctx, store.ReleaseIdempotencyKeyParams{
						ProjectID: p.ProjectID, Mode: string(p.Mode), Key: key, LockedAt: lockedAt,
					}); err != nil {
						logErr(r, log, "release idempotency key", err)
					}
					return
				}
				status := int32(rec.status) //nolint:gosec // HTTP status codes fit in int32
				if err := s.CompleteIdempotencyKey(ctx, store.CompleteIdempotencyKeyParams{
					ProjectID: p.ProjectID, Mode: string(p.Mode), Key: key, LockedAt: lockedAt,
					ResponseStatus: &status, ResponseBody: rec.body.Bytes(),
				}); err != nil {
					logErr(r, log, "complete idempotency key", err)
				}
			}()

			next.ServeHTTP(rec, r)
			finished = true
		})
	}
}

// answerDuplicate handles a request whose key is already held.
func answerDuplicate(w http.ResponseWriter, r *http.Request, s Store, log *slog.Logger, p auth.Principal, key string, hash []byte) {
	row, err := s.GetIdempotencyKey(r.Context(), store.GetIdempotencyKeyParams{
		ProjectID: p.ProjectID, Mode: string(p.Mode), Key: key,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// The holder released the key between our claim and this read.
		// Tell the client to retry; the retry will claim it cleanly.
		w.Header().Set("Retry-After", "1")
		httpx.WriteError(w, r, errInProgress)
		return
	case err != nil:
		fail(w, r, log, "read idempotency key", err)
		return
	}

	if subtle.ConstantTimeCompare(row.RequestHash, hash) != 1 {
		httpx.WriteError(w, r, errReused)
		return
	}
	if row.State != "completed" || row.ResponseStatus == nil {
		w.Header().Set("Retry-After", "1")
		httpx.WriteError(w, r, errInProgress)
		return
	}

	w.Header().Set(ReplayedHeader, "true")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(int(*row.ResponseStatus))
	_, _ = w.Write(row.ResponseBody) // the client may have gone; nothing to do
}

// recorder copies the response so it can be stored for replay.
type recorder struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (r *recorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	r.body.Write(b)
	return r.ResponseWriter.Write(b)
}

func requestHash(method, path string, body []byte) []byte {
	h := sha256.New()
	h.Write([]byte(method))
	h.Write([]byte{0})
	h.Write([]byte(path))
	h.Write([]byte{0})
	h.Write(body)
	return h.Sum(nil)
}

func validKey(k string) bool {
	if len(k) == 0 || len(k) > maxKeyLen {
		return false
	}
	for i := 0; i < len(k); i++ {
		if k[i] < 0x21 || k[i] > 0x7e {
			return false
		}
	}
	return true
}

func interval(d time.Duration) pgtype.Interval {
	return pgtype.Interval{Microseconds: d.Microseconds(), Valid: true}
}

func fail(w http.ResponseWriter, r *http.Request, log *slog.Logger, what string, err error) {
	logErr(r, log, what, err)
	httpx.WriteError(w, r, httpx.ErrInternal)
}

func logErr(r *http.Request, log *slog.Logger, what string, err error) {
	log.ErrorContext(r.Context(), what+" failed",
		"request_id", httpx.RequestID(r.Context()), "error", err)
}
