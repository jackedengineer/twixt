package email

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/fault"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/store"
)

// Why an address is suppressed.
const (
	SuppressedHardBounce = "hard_bounce"
	SuppressedComplaint  = "complaint"
	SuppressedManual     = "manual"
)

// ErrSuppressionNotFound means no such suppression exists for this project
// and mode.
var ErrSuppressionNotFound = errors.New("email: suppression not found")

// Suppress stops the project emailing address. Suppressing one that
// already is returns the existing suppression, with created false.
func (s *Service) Suppress(ctx context.Context, sc auth.Principal, address string) (sup store.Suppression, created bool, err error) {
	if address == "" {
		return sup, false, &fault.Input{Code: "parameter_missing", Param: "email",
			Message: "email is required.", Suggestion: `Send the address to suppress, for example {"email": "asha@example.com"}.`}
	}
	_, bare, ierr := parseAddress(address, "email")
	if ierr != nil {
		return sup, false, ierr
	}
	q := store.New(s.pool)
	sup, err = q.CreateSuppression(ctx, store.CreateSuppressionParams{
		ID: id.New("sup"), ProjectID: sc.ProjectID, Mode: string(sc.Mode), Address: bare, Reason: SuppressedManual,
	})
	if err == nil {
		return sup, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return sup, false, fmt.Errorf("email: suppress: %w", err)
	}
	sup, err = q.GetSuppressionByAddress(ctx, store.GetSuppressionByAddressParams{ProjectID: sc.ProjectID, Mode: string(sc.Mode), Address: bare})
	if err != nil {
		// Removed between the two statements; the caller can ask again.
		return sup, false, fmt.Errorf("email: read suppression: %w", err)
	}
	return sup, false, nil
}

// Unsuppress removes a suppression.
func (s *Service) Unsuppress(ctx context.Context, sc auth.Principal, suppressionID string) error {
	n, err := store.New(s.pool).DeleteSuppression(ctx, store.DeleteSuppressionParams{ID: suppressionID, ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
	if err == nil && n == 0 {
		return ErrSuppressionNotFound
	}
	return err
}

// SuppressionListParams filters and pages a listing, newest first.
type SuppressionListParams struct {
	// Address, when set, keeps only the suppression for that address.
	Address       string
	StartingAfter string
	Limit         int
}

// Suppressions returns a page of suppressions and whether more follow.
func (s *Service) Suppressions(ctx context.Context, sc auth.Principal, p SuppressionListParams) ([]store.Suppression, bool, error) {
	q := store.New(s.pool)
	args := store.ListSuppressionsParams{ProjectID: sc.ProjectID, Mode: string(sc.Mode), RowLimit: int32(p.Limit) + 1} //nolint:gosec // bounded by the caller
	if p.Address != "" {
		_, bare, ierr := parseAddress(p.Address, "email")
		if ierr != nil {
			return nil, false, ierr
		}
		args.Address = &bare
	}
	if p.StartingAfter != "" {
		cursor, err := q.GetSuppression(ctx, store.GetSuppressionParams{ID: p.StartingAfter, ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, &fault.Input{
				Code: "parameter_invalid", Param: "starting_after",
				Message:    "starting_after does not match a suppression in this project.",
				Suggestion: "Pass the id of the last suppression from the previous page.",
			}
		}
		if err != nil {
			return nil, false, fmt.Errorf("email: read cursor: %w", err)
		}
		args.AfterCreatedAt, args.AfterID = &cursor.CreatedAt, &cursor.ID
	}
	rows, err := q.ListSuppressions(ctx, args)
	if err != nil {
		return nil, false, fmt.Errorf("email: list suppressions: %w", err)
	}
	hasMore := len(rows) > p.Limit
	if hasMore {
		rows = rows[:p.Limit]
	}
	return rows, hasMore, nil
}

// refuseSuppressed returns an error naming the first recipient the project
// must not email, or nil.
func refuseSuppressed(ctx context.Context, q *store.Queries, sc auth.Principal, p SendParams, recipients []string) error {
	blocked, err := q.SuppressedAmong(ctx, store.SuppressedAmongParams{ProjectID: sc.ProjectID, Mode: string(sc.Mode), Addresses: recipients})
	if err != nil {
		return fmt.Errorf("email: check suppressions: %w", err)
	}
	if len(blocked) == 0 {
		return nil
	}
	param := "to"
	for _, l := range []struct {
		name string
		src  []string
	}{{"to", p.To}, {"cc", p.Cc}, {"bcc", p.Bcc}} {
		for i, raw := range l.src {
			if _, bare, ierr := parseAddress(raw, ""); ierr == nil && bare == blocked[0] {
				param = fmt.Sprintf("%s[%d]", l.name, i)
			}
		}
	}
	return &fault.Input{
		Code: "recipient_suppressed", Param: param,
		Message:    "This recipient is on the project's suppression list, so the email was not sent.",
		Suggestion: "Remove the recipient and send again. GET /v1/suppressions?email=the-address shows why it is suppressed; delete the suppression only if you know the address now works and its owner wants your email.",
	}
}
