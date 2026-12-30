// Package verify proves that a person controls a phone number or an email
// address by sending them a one-time code and checking what they type.
//
// A verification is created, receives one or more send attempts across its
// channels, and ends exactly once: verified, failed, expired, canceled or
// blocked. It is never deleted, so a caller can always ask what happened.
//
// Each operation runs in one database transaction. Test mode simulates
// delivery inside that transaction and sends nothing. Live mode holds the
// cost and queues the message there; a Deliverer sends it afterwards. Live
// mode sends by email only so far.
package verify

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/billing"
	"github.com/jackedengineer/twixt/internal/event"
	"github.com/jackedengineer/twixt/internal/fault"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/ipaddr"
	"github.com/jackedengineer/twixt/internal/metadata"
	"github.com/jackedengineer/twixt/internal/store"
)

// Limits. These bound what one stolen form or one attacker can cost.
const (
	// MaxFailedChecks is how many wrong codes end a verification.
	MaxFailedChecks = 5
	// MaxSends is how many messages one verification may send.
	MaxSends = 5
	// ResendCooldown is the minimum gap between sends.
	ResendCooldown = 30 * time.Second
	// MaxSendsPerRecipientPerHour caps messages to one address across all
	// of a project's verifications.
	MaxSendsPerRecipientPerHour = 10
	// MaxVerificationsPerIPPerHour caps the verifications one end-user
	// address can start in a project. It is far above what people sharing
	// an address behind a mobile carrier's NAT need, and far below what a
	// script requesting codes for number after number does.
	MaxVerificationsPerIPPerHour = 30

	DefaultCodeLength = 6
	MinCodeLength     = 4
	MaxCodeLength     = 8
	DefaultExpiresIn  = 600
	MinExpiresIn      = 60
	MaxExpiresIn      = 600
)

// Statuses of a verification.
const (
	StatusPending  = "pending"
	StatusVerified = "verified"
	StatusFailed   = "failed"
	StatusExpired  = "expired"
	StatusCanceled = "canceled"
	StatusBlocked  = "blocked"
)

var (
	// ErrNotFound means no such verification exists for this project and mode.
	ErrNotFound = errors.New("verify: not found")
	// ErrNotPending means the verification has already ended.
	ErrNotPending = errors.New("verify: not pending")
	// ErrLiveUnavailable means this server has no live sending configured.
	ErrLiveUnavailable = fault.ErrLiveUnavailable
	// ErrLiveNeedsEmail means a live verification has no email address:
	// email is the only channel with a live mode so far.
	ErrLiveNeedsEmail = errors.New("verify: live verification without an email address")
)

// InputError describes a request the caller can fix.
type InputError = fault.Input

// RateError means a limit was reached. RetryAfter is zero when waiting will
// not help.
type RateError struct {
	Code       string
	RetryAfter time.Duration
}

func (e *RateError) Error() string { return "verify: " + e.Code }

// Verification is a verification with its send attempts, oldest first.
type Verification struct {
	store.Verification
	Attempts []store.VerificationAttempt
}

// ResendAvailableAt is when another send is allowed, or nil if none is.
func (v Verification) ResendAvailableAt() *time.Time {
	if v.Status != StatusPending || v.SendCount >= MaxSends || v.LastSentAt == nil {
		return nil
	}
	t := v.LastSentAt.Add(ResendCooldown)
	return &t
}

// CreateParams is a request to verify someone.
type CreateParams struct {
	Phone, Email string
	// Channels in fallback order; empty means the default for the addresses.
	Channels []string
	// CodeLength and ExpiresIn (seconds); zero means the default.
	CodeLength, ExpiresIn int
	Metadata              map[string]string
	// IPAddress is the end user's address as the customer's server saw
	// it. Empty means the customer did not send one.
	IPAddress string
}

// CheckResult is the outcome of checking a code.
type CheckResult struct {
	Valid bool
	// Reason is empty when Valid.
	Reason       string
	Verification Verification
}

// Options configures live verifications.
type Options struct {
	// Live says live verifications can be sent. Without it every live
	// request is refused.
	Live bool
	// EmailPriceMicros is what one code sent by email costs, in
	// micro-rupees.
	EmailPriceMicros int64
	// CodeSecret keys the derivation of live codes. It must be long,
	// random and the same for every API and worker process.
	CodeSecret []byte
}

// Service runs verifications.
type Service struct {
	pool *pgxpool.Pool
	opts Options
}

// New returns a Service backed by pool.
func New(pool *pgxpool.Pool, opts Options) *Service { return &Service{pool: pool, opts: opts} }

// Create starts a verification and sends the first code. If the recipient
// already has a pending one it is returned instead, with created false, and
// the code is sent again when the cooldown allows: starting over must never
// hand out a fresh set of guesses.
func (s *Service) Create(ctx context.Context, sc auth.Principal, p CreateParams) (v Verification, created bool, err error) {
	in, ierr := validate(p)
	if ierr != nil {
		return Verification{}, false, ierr
	}
	if sc.Mode == apikey.Live {
		if !s.opts.Live {
			return Verification{}, false, ErrLiveUnavailable
		}
		// Live mode can only send by email so far, so a live verification
		// needs an email channel to fall back to.
		if !slices.Contains(in.channels, ChannelEmail) {
			return Verification{}, false, ErrLiveNeedsEmail
		}
	}

	// A concurrent request for the same recipient can win the insert after
	// we looked; the second pass then finds its row.
	for range 2 {
		var raced bool
		err = s.inTxWith(ctx, sc, func(tx pgx.Tx, q *store.Queries) error {
			existing, gerr := q.GetPendingVerificationForRecipient(ctx, store.GetPendingVerificationForRecipientParams{
				ProjectID: sc.ProjectID, Mode: string(sc.Mode), RecipientKey: in.key,
			})
			switch {
			case gerr == nil:
				v, err = s.resendIfAllowed(ctx, tx, q, sc, existing)
				return err
			case !errors.Is(gerr, pgx.ErrNoRows):
				return gerr
			}

			status, reason, berr := s.screen(ctx, q, sc, in)
			if berr != nil {
				return berr
			}
			ipKey := ipKeyOf(sc.ProjectID, in.ip)
			if status == StatusPending {
				if rerr := checkHourlyCap(ctx, q, sc, in.phone, in.email); rerr != nil {
					return rerr
				}
				if rerr := checkIPCap(ctx, q, sc, ipKey); rerr != nil {
					return rerr
				}
			}
			row, cerr := q.CreateVerification(ctx, store.CreateVerificationParams{
				ID: id.New("ver"), ProjectID: sc.ProjectID, Mode: string(sc.Mode),
				Status: status, Reason: reason,
				ToPhone: nilIfEmpty(in.phone), ToEmail: nilIfEmpty(in.email), RecipientKey: in.key,
				Channels: in.channels, CodeLength: int32(in.codeLength), //nolint:gosec // validated to 4..8
				Metadata:  in.metadata,
				ExpiresIn: pgtype.Interval{Microseconds: int64(in.expiresIn) * 1_000_000, Valid: true},
				IpKey:     ipKey,
			})
			if errors.Is(cerr, pgx.ErrNoRows) {
				raced = true
				return nil
			}
			if cerr != nil {
				return cerr
			}
			created = true
			if status != StatusPending {
				v = Verification{Verification: row}
				return emit(ctx, q, sc, event.VerificationBlocked, v)
			}
			row, delivered, derr := s.deliver(ctx, tx, q, row, row.Channels)
			if derr != nil {
				return derr
			}
			if v, err = load(ctx, q, row); err != nil {
				return err
			}
			if err = emit(ctx, q, sc, event.VerificationCreated, v); err != nil || delivered {
				return err
			}
			if v.Verification, err = q.EndVerification(ctx, store.EndVerificationParams{
				ID: row.ID, Status: StatusFailed, Reason: ptr("undeliverable"),
			}); err != nil {
				return err
			}
			return emit(ctx, q, sc, event.VerificationFailed, v)
		})
		if err != nil || !raced {
			return v, created, err
		}
	}
	return Verification{}, false, errors.New("verify: could not create or find a pending verification")
}

// Get returns one verification.
func (s *Service) Get(ctx context.Context, sc auth.Principal, verificationID string) (v Verification, err error) {
	err = s.inTx(ctx, sc, func(q *store.Queries) error {
		row, gerr := q.GetVerification(ctx, store.GetVerificationParams{ID: verificationID, ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
		if gerr != nil {
			return notFound(gerr)
		}
		v, err = load(ctx, q, row)
		return err
	})
	return v, err
}

// ListParams filters and pages a listing, newest first.
type ListParams struct {
	// Status, when set, keeps only verifications in that status.
	Status string
	// StartingAfter is the ID of the last verification on the previous page.
	StartingAfter string
	Limit         int
}

// List returns a page of verifications and whether more follow.
func (s *Service) List(ctx context.Context, sc auth.Principal, p ListParams) (page []Verification, hasMore bool, err error) {
	err = s.inTx(ctx, sc, func(q *store.Queries) error {
		args := store.ListVerificationsParams{
			ProjectID: sc.ProjectID, Mode: string(sc.Mode), Status: nilIfEmpty(p.Status),
			RowLimit: int32(p.Limit) + 1, //nolint:gosec // bounded by the caller
		}
		if p.StartingAfter != "" {
			cursor, gerr := q.GetVerification(ctx, store.GetVerificationParams{ID: p.StartingAfter, ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
			if errors.Is(gerr, pgx.ErrNoRows) {
				return &InputError{
					Code: "parameter_invalid", Param: "starting_after",
					Message:    "starting_after does not match a verification in this project.",
					Suggestion: "Pass the id of the last verification from the previous page.",
				}
			}
			if gerr != nil {
				return gerr
			}
			args.AfterCreatedAt, args.AfterID = &cursor.CreatedAt, &cursor.ID
		}
		rows, lerr := q.ListVerifications(ctx, args)
		if lerr != nil {
			return lerr
		}
		if hasMore = len(rows) > p.Limit; hasMore {
			rows = rows[:p.Limit]
		}
		ids := make([]string, len(rows))
		for i, r := range rows {
			ids[i] = r.ID
		}
		attempts, aerr := q.ListVerificationAttempts(ctx, ids)
		if aerr != nil {
			return aerr
		}
		byID := map[string][]store.VerificationAttempt{}
		for _, a := range attempts {
			byID[a.VerificationID] = append(byID[a.VerificationID], a)
		}
		page = make([]Verification, len(rows))
		for i, r := range rows {
			page[i] = Verification{Verification: r, Attempts: byID[r.ID]}
		}
		return nil
	})
	return page, hasMore, err
}

// Check tests a code. A wrong code is an ordinary result, not an error: it
// uses up one of the verification's guesses. A correct code works once.
func (s *Service) Check(ctx context.Context, sc auth.Principal, verificationID, code string) (res CheckResult, err error) {
	if !isCode(code) {
		return CheckResult{}, &InputError{
			Code: "parameter_invalid", Param: "code",
			Message:    "code must be 4 to 8 digits.",
			Suggestion: "Send the digits the user typed, as a string, with no spaces.",
		}
	}
	err = s.inTx(ctx, sc, func(q *store.Queries) error {
		row, gerr := q.GetVerificationForUpdate(ctx, store.GetVerificationForUpdateParams{ID: verificationID, ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
		if gerr != nil {
			return notFound(gerr)
		}
		v, lerr := load(ctx, q, row)
		if lerr != nil {
			return lerr
		}
		if row.Status != StatusPending {
			res = CheckResult{Reason: endedReason(row), Verification: v}
			return nil
		}

		// Compare against every address that was sent a code, without
		// stopping early, so timing does not reveal which one matched.
		matched, channel := "", ""
		for _, a := range v.Attempts {
			if !mayArrive(a) {
				continue
			}
			want := s.opts.code(row, a.Address)
			if subtle.ConstantTimeCompare([]byte(code), []byte(want)) == 1 {
				matched, channel = a.Address, a.Channel
			}
		}

		if matched == "" {
			row, gerr = q.RecordFailedVerificationCheck(ctx, store.RecordFailedVerificationCheckParams{ID: row.ID, MaxChecks: MaxFailedChecks})
			if gerr != nil {
				return gerr
			}
			res = CheckResult{Reason: "incorrect_code", Verification: Verification{Verification: row, Attempts: v.Attempts}}
			if row.Status == StatusFailed {
				res.Reason = "attempts_exhausted"
				return emit(ctx, q, sc, event.VerificationFailed, res.Verification)
			}
			return nil
		}
		row, gerr = q.MarkVerificationVerified(ctx, store.MarkVerificationVerifiedParams{ID: row.ID, VerifiedAddress: &matched, VerifiedChannel: &channel})
		if gerr != nil {
			return gerr
		}
		res = CheckResult{Valid: true, Verification: Verification{Verification: row, Attempts: v.Attempts}}
		return emit(ctx, q, sc, event.VerificationVerified, res.Verification)
	})
	return res, err
}

// Resend sends the code again: on every channel in order when channel is
// empty, otherwise on that channel only.
func (s *Service) Resend(ctx context.Context, sc auth.Principal, verificationID, channel string) (v Verification, err error) {
	err = s.inTxWith(ctx, sc, func(tx pgx.Tx, q *store.Queries) error {
		row, gerr := q.GetVerificationForUpdate(ctx, store.GetVerificationForUpdateParams{ID: verificationID, ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
		if gerr != nil {
			return notFound(gerr)
		}
		if row.Status != StatusPending {
			return ErrNotPending
		}
		channels := row.Channels
		if channel != "" {
			if !slices.Contains(row.Channels, channel) {
				return &InputError{
					Code: "parameter_invalid", Param: "channel",
					Message:    "channel is not one of this verification's channels.",
					Suggestion: "Use one of the values in the verification's channels field, or leave channel out.",
				}
			}
			channels = []string{channel}
		}
		if rerr := sendAllowed(row); rerr != nil {
			return rerr
		}
		if rerr := checkHourlyCap(ctx, q, sc, deref(row.ToPhone), deref(row.ToEmail)); rerr != nil {
			return rerr
		}
		if row, _, gerr = s.deliver(ctx, tx, q, row, channels); gerr != nil {
			return gerr
		}
		v, err = load(ctx, q, row)
		return err
	})
	return v, err
}

// Cancel ends a pending verification; its code stops working. Canceling one
// that is already canceled succeeds, so the call is safe to repeat.
func (s *Service) Cancel(ctx context.Context, sc auth.Principal, verificationID string) (v Verification, err error) {
	err = s.inTx(ctx, sc, func(q *store.Queries) error {
		row, gerr := q.GetVerificationForUpdate(ctx, store.GetVerificationForUpdateParams{ID: verificationID, ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
		if gerr != nil {
			return notFound(gerr)
		}
		switch row.Status {
		case StatusCanceled:
			v, err = load(ctx, q, row)
			return err
		case StatusPending:
		default:
			return ErrNotPending
		}
		if row, gerr = q.EndVerification(ctx, store.EndVerificationParams{ID: row.ID, Status: StatusCanceled, Reason: ptr("canceled_by_customer")}); gerr != nil {
			return gerr
		}
		if v, err = load(ctx, q, row); err != nil {
			return err
		}
		return emit(ctx, q, sc, event.VerificationCanceled, v)
	})
	return v, err
}

// inTx runs fn in a transaction, after first expiring any of the tenant's
// verifications that have run out of time. Doing that here means no
// operation can act on a verification that should already be over.
func (s *Service) inTx(ctx context.Context, sc auth.Principal, fn func(q *store.Queries) error) error {
	return s.inTxWith(ctx, sc, func(_ pgx.Tx, q *store.Queries) error { return fn(q) })
}

// inTxWith is inTx for operations that also move money, which needs the
// transaction itself.
func (s *Service) inTxWith(ctx context.Context, sc auth.Principal, fn func(tx pgx.Tx, q *store.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("verify: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	q := store.New(tx)
	expired, err := q.ExpireDueVerifications(ctx, store.ExpireDueVerificationsParams{ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
	if err != nil {
		return fmt.Errorf("verify: expire: %w", err)
	}
	if err := announceExpired(ctx, q, expired); err != nil {
		return err
	}
	if err := fn(tx, q); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("verify: commit: %w", err)
	}
	return nil
}

// ExpireDue expires verifications that have run out of time, for every
// tenant, and reports how many. The worker calls it so that a verification
// nobody asks about again still ends, and still announces that it did.
func (s *Service) ExpireDue(ctx context.Context) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("verify: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	q := store.New(tx)
	expired, err := q.ExpireAllDueVerifications(ctx, 500)
	if err != nil {
		return 0, fmt.Errorf("verify: expire: %w", err)
	}
	if err := announceExpired(ctx, q, expired); err != nil {
		return 0, err
	}
	return len(expired), tx.Commit(ctx)
}

func announceExpired(ctx context.Context, q *store.Queries, rows []store.Verification) error {
	for _, row := range rows {
		v, err := load(ctx, q, row)
		if err != nil {
			return err
		}
		tenant := auth.Principal{ProjectID: row.ProjectID, Mode: apikey.Mode(row.Mode)}
		if err := emit(ctx, q, tenant, event.VerificationExpired, v); err != nil {
			return err
		}
	}
	return nil
}

// emit records an event carrying the verification as the API returns it.
func emit(ctx context.Context, q *store.Queries, sc auth.Principal, typ string, v Verification) error {
	return event.Record(ctx, q, sc, event.New{Type: typ, ObjectType: "verification", ObjectID: v.ID, Snapshot: ToWire(v)})
}

// screen decides whether a new verification may send at all. A refusal is
// recorded as a blocked verification rather than returned as an error, so
// it shows up in the customer's own history with its reason.
func (s *Service) screen(ctx context.Context, q *store.Queries, sc auth.Principal, in input) (status string, reason *string, err error) {
	if in.phone == TestPhoneBlocked {
		return StatusBlocked, ptr("suspected_fraud"), nil
	}
	if in.phone != "" {
		allowed, aerr := q.GetProjectAllowedCountries(ctx, sc.ProjectID)
		if aerr != nil {
			return "", nil, aerr
		}
		if !slices.Contains(allowed, in.country) {
			return StatusBlocked, ptr("country_not_allowed"), nil
		}
	}
	return StatusPending, nil, nil
}

// resendIfAllowed handles a create for a recipient who already has a
// pending verification: send again if the limits allow, otherwise return
// it untouched.
func (s *Service) resendIfAllowed(ctx context.Context, tx pgx.Tx, q *store.Queries, sc auth.Principal, row store.Verification) (Verification, error) {
	if sendAllowed(row) == nil && checkHourlyCap(ctx, q, sc, deref(row.ToPhone), deref(row.ToEmail)) == nil {
		var err error
		if row, _, err = s.deliver(ctx, tx, q, row, row.Channels); err != nil {
			return Verification{}, err
		}
	}
	return load(ctx, q, row)
}

func sendAllowed(row store.Verification) error {
	if row.SendCount >= MaxSends {
		return &RateError{Code: "max_sends_reached"}
	}
	if row.LastSentAt != nil {
		if wait := time.Until(row.LastSentAt.Add(ResendCooldown)); wait > 0 {
			return &RateError{Code: "resend_too_soon", RetryAfter: wait}
		}
	}
	return nil
}

func checkHourlyCap(ctx context.Context, q *store.Queries, sc auth.Principal, phone, email string) error {
	n, err := q.CountRecentSendsToRecipient(ctx, store.CountRecentSendsToRecipientParams{
		ProjectID: sc.ProjectID, Mode: string(sc.Mode), Phone: nilIfEmpty(phone), Email: nilIfEmpty(email),
	})
	if err != nil {
		return err
	}
	if n >= MaxSendsPerRecipientPerHour {
		return &RateError{Code: "recipient_rate_limited"}
	}
	return nil
}

// ipKeyOf is what an end user's address is stored and counted as: a hash
// that also covers the project, so the same address in two projects cannot
// be matched up. Nil when there is no address to count.
func ipKeyOf(projectID, ip string) []byte {
	if ip == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(projectID + "\x00" + ip))
	return sum[:]
}

// checkIPCap refuses an address that has started too many verifications in
// the last hour. Requests from one address take turns until the
// transaction ends, so the count cannot be passed by sending them at once.
func checkIPCap(ctx context.Context, q *store.Queries, sc auth.Principal, ipKey []byte) error {
	if ipKey == nil {
		return nil
	}
	if err := q.LockVerificationIP(ctx, ipKey); err != nil {
		return err
	}
	n, err := q.CountRecentVerificationsFromIP(ctx, store.CountRecentVerificationsFromIPParams{
		ProjectID: sc.ProjectID, Mode: string(sc.Mode), IpKey: ipKey,
	})
	if err != nil {
		return err
	}
	if n >= MaxVerificationsPerIPPerHour {
		return &RateError{Code: "ip_rate_limited"}
	}
	return nil
}

// deliver tries channels in order until one takes the message, recording
// an attempt for each, and reports whether one did. In test mode the
// outcome is simulated at once. In live mode the message is paid for and
// queued, and a Deliverer sends it after this transaction commits.
func (s *Service) deliver(ctx context.Context, tx pgx.Tx, q *store.Queries, row store.Verification, channels []string) (store.Verification, bool, error) {
	var sends int32
	delivered := false
	live := row.Mode == string(apikey.Live)
	for _, ch := range channels {
		if row.SendCount+sends >= MaxSends {
			break
		}
		a := store.CreateVerificationAttemptParams{ID: id.New("att"), VerificationID: row.ID, Channel: ch, Address: addressOf(ch)}
		now := time.Now().UTC()
		switch {
		case live && ch != ChannelEmail:
			a.Status, a.Reason = attemptSkipped, ptr("channel_unavailable")
		case live:
			blocked, err := suppressed(ctx, q, row)
			if err != nil {
				return row, false, err
			}
			if blocked {
				a.Status, a.Reason = attemptSkipped, ptr(reasonSuppressed)
				break
			}
			// Refused, with nothing stored, if the project may not spend.
			if err := billing.Hold(ctx, tx, row.ProjectID, s.opts.EmailPriceMicros, a.ID); err != nil {
				return row, false, err
			}
			a.Status, a.CostMicros, a.NextAttemptAt = attemptQueued, s.opts.EmailPriceMicros, &now
			sends++
			delivered = true
		default:
			status, reason := simulate(row, ch)
			a.Status, a.Reason = status, nilIfEmpty(reason)
			if status != attemptSkipped {
				a.SentAt = &now
				sends++
			}
			if status == attemptDelivered {
				a.DeliveredAt = a.SentAt
				delivered = true
			}
		}
		if err := q.CreateVerificationAttempt(ctx, a); err != nil {
			return row, false, err
		}
		if delivered {
			break
		}
	}
	if sends == 0 {
		return row, delivered, nil
	}
	row, err := q.RecordVerificationSends(ctx, store.RecordVerificationSendsParams{ID: row.ID, Sends: sends})
	return row, delivered, err
}

// suppressed says whether the project must not email the address being
// verified, because it bounced for good, its owner complained, or the
// customer said so.
func suppressed(ctx context.Context, q *store.Queries, row store.Verification) (bool, error) {
	blocked, err := q.SuppressedAmong(ctx, store.SuppressedAmongParams{ProjectID: row.ProjectID, Mode: row.Mode, Addresses: []string{deref(row.ToEmail)}})
	if err != nil {
		return false, fmt.Errorf("verify: check suppressions: %w", err)
	}
	return len(blocked) > 0, nil
}

func load(ctx context.Context, q *store.Queries, row store.Verification) (Verification, error) {
	attempts, err := q.ListVerificationAttempts(ctx, []string{row.ID})
	if err != nil {
		return Verification{}, err
	}
	return Verification{Verification: row, Attempts: attempts}, nil
}

// endedReason is what a check reports for a verification that is over.
func endedReason(row store.Verification) string {
	switch row.Status {
	case StatusVerified:
		return "already_verified"
	case StatusExpired:
		return "expired"
	case StatusFailed:
		if deref(row.Reason) == "attempts_exhausted" {
			return "attempts_exhausted"
		}
	}
	return row.Status
}

type input struct {
	phone, email, country string
	key                   []byte
	// ip is the unit the end user's address is counted under, or empty
	// when there is nothing to count.
	ip                    string
	channels              []string
	codeLength, expiresIn int
	metadata              []byte
}

func validate(p CreateParams) (input, *InputError) {
	var in input
	if p.Phone == "" && p.Email == "" {
		return in, &InputError{
			Code: "parameter_missing", Param: "to",
			Message:    "to must contain a phone_number, an email, or both.",
			Suggestion: `Send for example {"to": {"phone_number": "+919876543210"}}.`,
		}
	}
	var ierr *InputError
	if p.Phone != "" {
		if in.phone, in.country, ierr = normalizePhone(p.Phone); ierr != nil {
			return in, ierr
		}
	}
	if p.Email != "" {
		if in.email, ierr = normalizeEmail(p.Email); ierr != nil {
			return in, ierr
		}
	}
	in.key = recipientKey(in.phone, in.email)

	if p.IPAddress != "" {
		addr, err := netip.ParseAddr(p.IPAddress)
		if err != nil {
			return in, &InputError{Code: "parameter_invalid", Param: "ip_address",
				Message:    "ip_address is not an IPv4 or IPv6 address.",
				Suggestion: `Send the end user's address alone, such as "203.0.113.24", with no port. Leave the field out if you do not have it.`}
		}
		// An address that identifies nobody is not counted: behind a
		// misconfigured proxy every user would share it, and the limit
		// would lock real people out.
		if ipaddr.IdentifiesSomeone(addr) {
			in.ip = ipaddr.Bucket(addr)
		}
	}

	in.channels = p.Channels
	if len(in.channels) == 0 {
		if in.phone != "" {
			in.channels = append(in.channels, ChannelSMS)
		}
		if in.email != "" {
			in.channels = append(in.channels, ChannelEmail)
		}
	}
	used := map[string]bool{}
	for i, ch := range in.channels {
		param := fmt.Sprintf("channels[%d]", i)
		if ch != ChannelSMS && ch != ChannelWhatsApp && ch != ChannelEmail {
			return in, &InputError{Code: "parameter_invalid", Param: param,
				Message: "Unknown channel.", Suggestion: "Use sms, whatsapp or email."}
		}
		if slices.Contains(in.channels[:i], ch) {
			return in, &InputError{Code: "parameter_invalid", Param: param,
				Message: "A channel is listed twice.", Suggestion: "List each channel once, in the order to try them."}
		}
		addr := addressOf(ch)
		if (addr == AddressPhone && in.phone == "") || (addr == AddressEmail && in.email == "") {
			return in, &InputError{Code: "parameter_invalid", Param: param,
				Message:    "This channel needs an address that was not provided.",
				Suggestion: "sms and whatsapp need to.phone_number; email needs to.email."}
		}
		used[addr] = true
	}
	if in.phone != "" && !used[AddressPhone] {
		return in, &InputError{Code: "parameter_invalid", Param: "channels",
			Message: "to.phone_number was given but no channel uses it.", Suggestion: "Add sms or whatsapp to channels, or remove to.phone_number."}
	}
	if in.email != "" && !used[AddressEmail] {
		return in, &InputError{Code: "parameter_invalid", Param: "channels",
			Message: "to.email was given but no channel uses it.", Suggestion: "Add email to channels, or remove to.email."}
	}

	in.codeLength = p.CodeLength
	if in.codeLength == 0 {
		in.codeLength = DefaultCodeLength
	}
	if in.codeLength < MinCodeLength || in.codeLength > MaxCodeLength {
		return in, &InputError{Code: "parameter_invalid", Param: "code_length",
			Message: "code_length must be between 4 and 8.", Suggestion: "Leave it out to use 6 digits."}
	}
	in.expiresIn = p.ExpiresIn
	if in.expiresIn == 0 {
		in.expiresIn = DefaultExpiresIn
	}
	if in.expiresIn < MinExpiresIn || in.expiresIn > MaxExpiresIn {
		return in, &InputError{Code: "parameter_invalid", Param: "expires_in",
			Message: "expires_in must be between 60 and 600 seconds.", Suggestion: "Leave it out to use 600 seconds."}
	}

	if in.metadata, ierr = metadata.Encode(p.Metadata); ierr != nil {
		return in, ierr
	}
	return in, nil
}

func isCode(s string) bool {
	if len(s) < MinCodeLength || len(s) > MaxCodeLength {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func ptr(s string) *string { return &s }
