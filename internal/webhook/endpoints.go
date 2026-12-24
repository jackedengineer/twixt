// Package webhook tells customers' servers about events: it manages their
// endpoints, and delivers each event to them signed, with retries.
package webhook

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/event"
	"github.com/jackedengineer/twixt/internal/fault"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/sealed"
	"github.com/jackedengineer/twixt/internal/store"
)

// MaxEndpoints is how many endpoints a project may have per mode.
const MaxEndpoints = 10

// AllEvents subscribes an endpoint to every event type.
const AllEvents = "*"

var (
	// ErrEndpointNotFound means no such endpoint exists for this project and mode.
	ErrEndpointNotFound = errors.New("webhook: endpoint not found")
	// ErrEventNotFound means no such event exists for this project and mode.
	ErrEventNotFound = errors.New("webhook: event not found")
)

// Options configure the package.
type Options struct {
	// AllowPrivateTargets permits http:// URLs and non-public addresses.
	// It exists for local development and tests and must be off in
	// production.
	AllowPrivateTargets bool
	// Secrets seals signing secrets before they are stored.
	Secrets sealed.Keys
}

// Service manages endpoints and reads events.
type Service struct {
	pool *pgxpool.Pool
	opts Options
}

// New returns a Service backed by pool.
func New(pool *pgxpool.Pool, opts Options) *Service { return &Service{pool: pool, opts: opts} }

// CreateParams describes a new endpoint.
type CreateParams struct {
	URL string
	// Events to deliver; empty means all.
	Events      []string
	Description string
}

// CreateEndpoint registers an endpoint. The returned row holds the signing
// secret, which is shown to the customer only now.
func (s *Service) CreateEndpoint(ctx context.Context, sc auth.Principal, p CreateParams) (store.WebhookEndpoint, error) {
	target, ierr := s.validateURL(p.URL)
	if ierr != nil {
		return store.WebhookEndpoint{}, ierr
	}
	events := p.Events
	if len(events) == 0 {
		events = []string{AllEvents}
	}
	for i, e := range events {
		if e != AllEvents && !slices.Contains(event.Types, e) {
			return store.WebhookEndpoint{}, &fault.Input{Code: "parameter_invalid", Param: fmt.Sprintf("events[%d]", i),
				Message:    "Unknown event type.",
				Suggestion: `Use "*" for every event, or types such as verification.verified and email.bounced. The API reference lists them all.`}
		}
		if slices.Contains(events[:i], e) {
			return store.WebhookEndpoint{}, &fault.Input{Code: "parameter_invalid", Param: fmt.Sprintf("events[%d]", i),
				Message: "An event type is listed twice.", Suggestion: "List each event type once."}
		}
	}
	if len(p.Description) > 200 {
		return store.WebhookEndpoint{}, &fault.Input{Code: "parameter_invalid", Param: "description",
			Message: "description can be at most 200 characters.", Suggestion: "Shorten it."}
	}
	secret, err := NewSecret()
	if err != nil {
		return store.WebhookEndpoint{}, fmt.Errorf("webhook: generate secret: %w", err)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return store.WebhookEndpoint{}, fmt.Errorf("webhook: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	q := store.New(tx)
	// Serialize creates per project so two requests cannot both pass the
	// count below.
	if _, err := tx.Exec(ctx, "SELECT 1 FROM projects WHERE id = $1 FOR UPDATE", sc.ProjectID); err != nil {
		return store.WebhookEndpoint{}, fmt.Errorf("webhook: lock project: %w", err)
	}
	n, err := q.CountWebhookEndpoints(ctx, store.CountWebhookEndpointsParams{ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
	if err != nil {
		return store.WebhookEndpoint{}, fmt.Errorf("webhook: count: %w", err)
	}
	if n >= MaxEndpoints {
		return store.WebhookEndpoint{}, &fault.Input{Code: "webhook_endpoint_limit_reached",
			Message:    "A project can have at most 10 webhook endpoints in each mode.",
			Suggestion: "Delete an endpoint you no longer use, or route several event types to one endpoint."}
	}
	endpointID := id.New("whe")
	stored, err := s.opts.Secrets.Seal(secret, endpointID)
	if err != nil {
		return store.WebhookEndpoint{}, fmt.Errorf("webhook: seal secret: %w", err)
	}
	row, err := q.CreateWebhookEndpoint(ctx, store.CreateWebhookEndpointParams{
		ID: endpointID, ProjectID: sc.ProjectID, Mode: string(sc.Mode),
		Url: target, Events: events, Description: p.Description, Secret: stored,
	})
	if err != nil {
		return store.WebhookEndpoint{}, fmt.Errorf("webhook: create: %w", err)
	}
	// The caller is shown the secret itself, this once. Every later read
	// returns the row as stored, which nothing but the worker can open.
	row.Secret = secret
	return row, tx.Commit(ctx)
}

// GetEndpoint returns one endpoint.
func (s *Service) GetEndpoint(ctx context.Context, sc auth.Principal, endpointID string) (store.WebhookEndpoint, error) {
	row, err := store.New(s.pool).GetWebhookEndpoint(ctx, store.GetWebhookEndpointParams{ID: endpointID, ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, ErrEndpointNotFound
	}
	return row, err
}

// ListEndpoints returns the project's endpoints, newest first.
func (s *Service) ListEndpoints(ctx context.Context, sc auth.Principal) ([]store.WebhookEndpoint, error) {
	return store.New(s.pool).ListWebhookEndpoints(ctx, store.ListWebhookEndpointsParams{ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
}

// DeleteEndpoint removes an endpoint. Deliveries still pending for it are
// abandoned the next time they come due.
func (s *Service) DeleteEndpoint(ctx context.Context, sc auth.Principal, endpointID string) error {
	n, err := store.New(s.pool).DeleteWebhookEndpoint(ctx, store.DeleteWebhookEndpointParams{ID: endpointID, ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
	if err == nil && n == 0 {
		return ErrEndpointNotFound
	}
	return err
}

// Event is an event with its deliveries.
type Event struct {
	store.Event
	Deliveries []store.WebhookDelivery
}

// GetEvent returns one event.
func (s *Service) GetEvent(ctx context.Context, sc auth.Principal, eventID string) (Event, error) {
	q := store.New(s.pool)
	row, err := q.GetEvent(ctx, store.GetEventParams{ID: eventID, ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, ErrEventNotFound
	}
	if err != nil {
		return Event{}, err
	}
	deliveries, err := q.ListWebhookDeliveriesForEvents(ctx, []string{row.ID})
	return Event{Event: row, Deliveries: deliveries}, err
}

// ListEventsParams filters and pages a listing, newest first.
type ListEventsParams struct {
	Type, ObjectID, StartingAfter string
	Limit                         int
}

// ListEvents returns a page of events and whether more follow.
func (s *Service) ListEvents(ctx context.Context, sc auth.Principal, p ListEventsParams) ([]Event, bool, error) {
	q := store.New(s.pool)
	args := store.ListEventsParams{
		ProjectID: sc.ProjectID, Mode: string(sc.Mode), Type: nilIfEmpty(p.Type), ObjectID: nilIfEmpty(p.ObjectID),
		RowLimit: int32(p.Limit) + 1, //nolint:gosec // bounded by the caller
	}
	if p.StartingAfter != "" {
		cursor, err := q.GetEvent(ctx, store.GetEventParams{ID: p.StartingAfter, ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, &fault.Input{Code: "parameter_invalid", Param: "starting_after",
				Message:    "starting_after does not match an event in this project.",
				Suggestion: "Pass the id of the last event from the previous page."}
		}
		if err != nil {
			return nil, false, err
		}
		args.AfterCreatedAt, args.AfterID = &cursor.CreatedAt, &cursor.ID
	}
	rows, err := q.ListEvents(ctx, args)
	if err != nil {
		return nil, false, err
	}
	hasMore := len(rows) > p.Limit
	if hasMore {
		rows = rows[:p.Limit]
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	deliveries, err := q.ListWebhookDeliveriesForEvents(ctx, ids)
	if err != nil {
		return nil, false, err
	}
	byEvent := map[string][]store.WebhookDelivery{}
	for _, d := range deliveries {
		byEvent[d.EventID] = append(byEvent[d.EventID], d)
	}
	page := make([]Event, len(rows))
	for i, r := range rows {
		page[i] = Event{Event: r, Deliveries: byEvent[r.ID]}
	}
	return page, hasMore, nil
}

// validateURL checks what can be checked when an endpoint is saved. The
// guard in the delivery client is what actually enforces the address rule;
// rejecting obvious mistakes here just gives the customer an early, clear
// error.
func (s *Service) validateURL(raw string) (string, *fault.Input) {
	bad := func(msg, suggestion string) (string, *fault.Input) {
		return "", &fault.Input{Code: "parameter_invalid", Param: "url", Message: msg, Suggestion: suggestion}
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", &fault.Input{Code: "parameter_missing", Param: "url",
			Message: "url is required.", Suggestion: "Send the HTTPS URL of the endpoint on your server that will receive events."}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || len(raw) > 2048 {
		return bad("url is not a valid URL.", "Send an absolute URL such as https://example.com/webhooks/twixt.")
	}
	if u.User != nil {
		return bad("url must not contain a username or password.", "Verify deliveries with the signing secret instead of credentials in the URL.")
	}
	if u.Fragment != "" {
		return bad("url must not contain a fragment.", "Remove everything from the # onward.")
	}
	if s.opts.AllowPrivateTargets {
		if u.Scheme != "https" && u.Scheme != "http" {
			return bad("url must use https or http.", "Send an absolute URL such as https://example.com/webhooks/twixt.")
		}
		return u.String(), nil
	}
	if u.Scheme != "https" {
		return bad("url must use https.", "Webhook payloads contain personal data, so they are only delivered over TLS.")
	}
	host := strings.ToLower(u.Hostname())
	if ip, perr := netip.ParseAddr(host); perr == nil && !publicAddress(ip) {
		return bad("url points to a private or reserved address.", "Use a publicly reachable address.")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return bad("url points to a local hostname.", "Use a publicly reachable hostname. To receive events on your own machine, expose it through a tunnel.")
	}
	return u.String(), nil
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
