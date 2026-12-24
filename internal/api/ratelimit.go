package api

import (
	"crypto/sha256"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/ratelimit"
)

// Limits bound how fast callers may use the service. A nil limiter
// switches that limit off.
type Limits struct {
	// API is requests per project and mode on /v1.
	API *ratelimit.Limiter
	// BadKeys is requests with a missing or invalid key per address. It
	// keeps a flood of guesses away from the database.
	BadKeys *ratelimit.Limiter
	// SignIn is sign-in attempts per address.
	SignIn *ratelimit.Limiter
	// Dashboard is dashboard requests per signed-in user.
	Dashboard *ratelimit.Limiter
	// TrustedProxies is how many of our own reverse proxies are in front
	// of the server; see httpx.ClientIP.
	TrustedProxies int
}

var (
	errProjectTooFast = httpx.Error{
		Status: http.StatusTooManyRequests, Type: httpx.TypeRateLimit, Code: "rate_limit_exceeded",
		Message:    "This project is making requests too fast.",
		Suggestion: "Wait for the number of seconds in the Retry-After header, then retry. Use the same Idempotency-Key; it was not used up. The RateLimit-Remaining header on every response shows how close you are.",
	}
	errAddressTooFast = httpx.Error{
		Status: http.StatusTooManyRequests, Type: httpx.TypeRateLimit, Code: "rate_limit_exceeded",
		Message:    "Too many requests from this address.",
		Suggestion: "Wait for the number of seconds in the Retry-After header, then try again.",
	}
	errUserTooFast = httpx.Error{
		Status: http.StatusTooManyRequests, Type: httpx.TypeRateLimit, Code: "rate_limit_exceeded",
		Message:    "The dashboard is making requests too fast for this user.",
		Suggestion: "Wait for the number of seconds in the Retry-After header. Closing other dashboard tabs lowers the rate.",
	}
	errBadKeysTooFast = httpx.Error{
		Status: http.StatusTooManyRequests, Type: httpx.TypeRateLimit, Code: "rate_limit_exceeded",
		Message:    "Too many requests with a missing or invalid API key from this address.",
		Suggestion: "Fix the key before retrying: send 'Authorization: Bearer sk_test_...' with a key from the dashboard. Then wait for the number of seconds in the Retry-After header.",
	}
)

func seconds(d time.Duration) string { return strconv.Itoa(int(math.Ceil(d.Seconds()))) }

func writeTooFast(w http.ResponseWriter, r *http.Request, e httpx.Error, wait time.Duration) {
	w.Header().Set("Retry-After", seconds(max(wait, time.Second)))
	httpx.WriteError(w, r, e)
}

// limit takes one request from the caller's bucket, or refuses with 429.
// key names the caller; it runs after whatever identifies them. With
// headers set, every response reports the caller's standing.
func limit(l *ratelimit.Limiter, key func(*http.Request) string, tooFast httpx.Error, headers bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if l == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			d := l.Allow(key(r))
			if headers {
				w.Header().Set("RateLimit-Limit", strconv.Itoa(d.Limit))
				w.Header().Set("RateLimit-Remaining", strconv.Itoa(d.Remaining))
				w.Header().Set("RateLimit-Reset", seconds(d.Reset))
			}
			if !d.Allowed {
				writeTooFast(w, r, tooFast, d.RetryAfter)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// limitBadKeys refuses an address that keeps sending requests the next
// handler answers with 401. It sits before authentication, so once an
// address is refused its requests cost no key lookup.
//
// Requests with a good key never count, so a customer's server is not
// slowed by its own volume. A key that has just been accepted is also let
// through while its address is refused: a working server must not be
// stopped because something else behind the same address, such as a
// misconfigured second service, is sending a bad key.
func limitBadKeys(l *ratelimit.Limiter, trustedProxies int) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if l == nil {
			return next
		}
		good := &recentKeys{seen: map[[sha256.Size]byte]time.Time{}}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := httpx.ClientIP(r, trustedProxies)
			presented := sha256.Sum256([]byte(r.Header.Get("Authorization")))
			if out, wait := l.Exhausted(ip); out && !good.has(presented) {
				writeTooFast(w, r, errBadKeysTooFast, wait)
				return
			}
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)
			if ww.Status() == http.StatusUnauthorized {
				l.Allow(ip)
			} else {
				good.add(presented)
			}
		})
	}
}

// recentKeys remembers, by hash, credentials that authenticated in the last
// minute. It decides nothing about access: a remembered key is still looked
// up, so revoking one takes effect at once.
type recentKeys struct {
	mu   sync.Mutex
	seen map[[sha256.Size]byte]time.Time
}

const (
	recentKeyFor = time.Minute
	recentKeyMax = 10_000
)

func (k *recentKeys) has(h [sha256.Size]byte) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return time.Since(k.seen[h]) < recentKeyFor
}

func (k *recentKeys) add(h [sha256.Size]byte) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.seen) >= recentKeyMax {
		for old, at := range k.seen {
			if time.Since(at) >= recentKeyFor {
				delete(k.seen, old)
			}
		}
		if len(k.seen) >= recentKeyMax {
			return // full of live entries; an unremembered key only waits
		}
	}
	k.seen[h] = time.Now()
}
