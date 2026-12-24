// Package domain manages the domains a project sends email from.
//
// A live domain is registered with the mail provider, which returns DNS
// records for the customer to publish and later reports whether it found
// them. Only a verified domain can send live email. A test domain touches
// nothing outside the database; it exists so the same calls can be
// rehearsed with a test key.
package domain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/event"
	"github.com/jackedengineer/twixt/internal/fault"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/store"
)

// Statuses of a domain.
const (
	StatusPending  = "pending"
	StatusVerified = "verified"
	StatusFailed   = "failed"
)

// MaxPerProject is how many domains a project may have in each mode.
const MaxPerProject = 10

// TestDomainFails is the test-mode domain that fails verification.
const TestDomainFails = "fails.twixt.test"

var (
	// ErrNotFound means no such domain exists for this project and mode.
	ErrNotFound = errors.New("domain: not found")
	// ErrTaken means another project holds the domain.
	ErrTaken = errors.New("domain: taken")
	// ErrLimitReached means the project has MaxPerProject domains.
	ErrLimitReached = errors.New("domain: limit reached")
)

// Record is one DNS record the customer must publish.
type Record struct {
	Type  string `json:"type"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Provider registers domains with the mail provider.
type Provider interface {
	// Provision registers name, replacing any earlier registration of it,
	// and returns the records that prove control of it.
	Provision(ctx context.Context, name string) ([]Record, error)
	// Check reports the domain's status: one of the Status constants.
	Check(ctx context.Context, name string) (string, error)
	// Remove withdraws the registration. Removing one that does not exist
	// succeeds.
	Remove(ctx context.Context, name string) error
}

// Options configures the service.
type Options struct {
	// Provider registers live domains. Nil means live domains cannot be
	// added.
	Provider Provider
	// Reserved are domains no project may claim, such as the one Twixt
	// itself sends from. Subdomains of them are reserved too.
	Reserved []string
}

// Service manages domains.
type Service struct {
	pool *pgxpool.Pool
	opts Options
}

// New returns a Service backed by pool.
func New(pool *pgxpool.Pool, opts Options) *Service { return &Service{pool: pool, opts: opts} }

// Create adds a domain and returns the records to publish. Adding one the
// project already has returns it, with created false; if that one had
// failed it is started again.
func (s *Service) Create(ctx context.Context, sc auth.Principal, name string) (d store.Domain, created bool, err error) {
	name, ierr := Normalize(name)
	if ierr != nil {
		return store.Domain{}, false, ierr
	}
	live := sc.Mode == apikey.Live
	if live && s.opts.Provider == nil {
		return store.Domain{}, false, fault.ErrLiveUnavailable
	}
	if live && slices.ContainsFunc(s.opts.Reserved, func(r string) bool { return name == r || strings.HasSuffix(name, "."+r) }) {
		return store.Domain{}, false, ErrTaken
	}

	// A concurrent request from this project can win the insert after we
	// looked; the second pass then finds its row.
	for range 2 {
		d, created, err = s.create(ctx, sc, name)
		if !errors.Is(err, errRaced) {
			return d, created, err
		}
	}
	// Still no row of ours, so the claim belongs to another project.
	return store.Domain{}, false, ErrTaken
}

var errRaced = errors.New("domain: lost the insert")

func (s *Service) create(ctx context.Context, sc auth.Principal, name string) (d store.Domain, created bool, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return d, false, fmt.Errorf("domain: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	q := store.New(tx)

	d, err = q.LockDomainByName(ctx, store.LockDomainByNameParams{ProjectID: sc.ProjectID, Mode: string(sc.Mode), Name: name})
	switch {
	case err == nil && d.Status != StatusFailed:
		return d, false, nil
	case err == nil:
		if d, err = q.RestartDomain(ctx, d.ID); err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23505" {
				return d, false, ErrTaken
			}
			return d, false, fmt.Errorf("domain: restart: %w", err)
		}
	case errors.Is(err, pgx.ErrNoRows):
		n, cerr := q.CountDomains(ctx, store.CountDomainsParams{ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
		if cerr != nil {
			return d, false, fmt.Errorf("domain: count: %w", cerr)
		}
		if n >= MaxPerProject {
			return d, false, ErrLimitReached
		}
		d, err = q.CreateDomain(ctx, store.CreateDomainParams{ID: id.New("dom"), ProjectID: sc.ProjectID, Mode: string(sc.Mode), Name: name})
		if errors.Is(err, pgx.ErrNoRows) {
			return d, false, errRaced
		}
		if err != nil {
			return d, false, fmt.Errorf("domain: create: %w", err)
		}
		created = true
	default:
		return d, false, fmt.Errorf("domain: read: %w", err)
	}

	// The row above is the claim on the name, so nobody else can be
	// registering it now. If anything below fails the claim rolls back,
	// and the next attempt replaces whatever was registered.
	records := testRecords(name)
	if sc.Mode == apikey.Live {
		if records, err = s.opts.Provider.Provision(ctx, name); err != nil {
			return d, false, fmt.Errorf("domain: provision: %w", err)
		}
	}
	raw, err := json.Marshal(records)
	if err != nil {
		return d, false, fmt.Errorf("domain: encode records: %w", err)
	}
	if d, err = q.SetDomainRecords(ctx, store.SetDomainRecordsParams{ID: d.ID, DnsRecords: raw}); err != nil {
		return d, false, fmt.Errorf("domain: save records: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return d, false, fmt.Errorf("domain: commit: %w", err)
	}
	return d, created, nil
}

// Get returns one domain.
func (s *Service) Get(ctx context.Context, sc auth.Principal, domainID string) (store.Domain, error) {
	d, err := store.New(s.pool).GetDomain(ctx, store.GetDomainParams{ID: domainID, ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

// List returns the project's domains, newest first.
func (s *Service) List(ctx context.Context, sc auth.Principal) ([]store.Domain, error) {
	return store.New(s.pool).ListDomains(ctx, store.ListDomainsParams{ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
}

// Verify checks the domain's records now and returns it up to date.
func (s *Service) Verify(ctx context.Context, sc auth.Principal, domainID string) (store.Domain, error) {
	d, err := s.Get(ctx, sc, domainID)
	if err != nil {
		return d, err
	}
	return s.refresh(ctx, d)
}

// Delete removes a domain and withdraws its registration.
func (s *Service) Delete(ctx context.Context, sc auth.Principal, domainID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("domain: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	d, err := store.New(tx).DeleteDomain(ctx, store.DeleteDomainParams{ID: domainID, ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("domain: delete: %w", err)
	}
	// A failed domain gave its name up, and another project may hold the
	// registration by now.
	if d.Mode == string(apikey.Live) && d.Status != StatusFailed && s.opts.Provider != nil {
		if err := s.opts.Provider.Remove(ctx, d.Name); err != nil {
			return fmt.Errorf("domain: remove registration: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// CheckDue asks the provider about live domains that are due a look and
// reports how many it checked. The worker calls it, so a domain becomes
// verified without anyone asking.
func (s *Service) CheckDue(ctx context.Context) (int, error) {
	if s.opts.Provider == nil {
		return 0, nil
	}
	due, err := store.New(s.pool).ClaimDomainsToCheck(ctx, 20)
	if err != nil {
		return 0, fmt.Errorf("domain: claim due: %w", err)
	}
	var first error
	for _, d := range due {
		if _, err := s.refresh(ctx, d); err != nil && first == nil {
			first = fmt.Errorf("domain: check %s: %w", d.ID, err)
		}
	}
	return len(due), first
}

// refresh finds the domain's current status and records a change.
func (s *Service) refresh(ctx context.Context, d store.Domain) (store.Domain, error) {
	status := StatusVerified
	switch {
	case d.Mode != string(apikey.Live):
		if d.Name == TestDomainFails {
			status = StatusFailed
		}
	case d.Status == StatusFailed:
		// Its registration may belong to another project by now. Adding
		// the domain again is how a failed one restarts.
		return d, nil
	case s.opts.Provider == nil:
		return d, fault.ErrLiveUnavailable
	default:
		var err error
		if status, err = s.opts.Provider.Check(ctx, d.Name); err != nil {
			return d, err
		}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return d, fmt.Errorf("domain: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	q := store.New(tx)
	if status == d.Status {
		if err := q.TouchDomainChecked(ctx, d.ID); err != nil {
			return d, err
		}
		return d, tx.Commit(ctx)
	}
	changed, err := q.SetDomainStatus(ctx, store.SetDomainStatusParams{ID: d.ID, Status: status, Was: d.Status})
	if errors.Is(err, pgx.ErrNoRows) {
		// Someone else recorded a change first; theirs stands.
		return s.Get(ctx, auth.Principal{ProjectID: d.ProjectID, Mode: apikey.Mode(d.Mode)}, d.ID)
	}
	if err != nil {
		return d, fmt.Errorf("domain: set status: %w", err)
	}
	if typ := map[string]string{StatusVerified: event.DomainVerified, StatusFailed: event.DomainFailed}[status]; typ != "" {
		tenant := auth.Principal{ProjectID: d.ProjectID, Mode: apikey.Mode(d.Mode)}
		if err := event.Record(ctx, q, tenant, event.New{Type: typ, ObjectType: "domain", ObjectID: d.ID, Snapshot: ToWire(changed)}); err != nil {
			return d, err
		}
	}
	return changed, tx.Commit(ctx)
}

var label = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Normalize returns name in the form domains are stored in, or says what
// is wrong with it.
func Normalize(name string) (string, *fault.Input) {
	if strings.TrimSpace(name) == "" {
		return "", &fault.Input{Code: "parameter_missing", Param: "name",
			Message: "name is required.", Suggestion: `Send the domain you send email from, for example {"name": "acme.example"}.`}
	}
	invalid := &fault.Input{Code: "parameter_invalid", Param: "name",
		Message:    "name is not a valid domain.",
		Suggestion: `Send only the domain, such as "acme.example" or "mail.acme.example": no scheme, path, port or address. Write a non-ASCII domain in its "xn--" form.`}
	name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	labels := strings.Split(name, ".")
	if len(name) > 253 || len(labels) < 2 {
		return "", invalid
	}
	for _, l := range labels {
		if !label.MatchString(l) {
			return "", invalid
		}
	}
	// A numeric last label is an IP address, not a domain.
	if strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return "", invalid
	}
	return name, nil
}

// testRecords are placeholders with the shape of real ones.
func testRecords(name string) []Record {
	out := make([]Record, 3)
	for i := range out {
		token := fmt.Sprintf("twixttest%d", i+1)
		out[i] = Record{Type: "CNAME", Name: token + "._domainkey." + name, Value: token + ".dkim.twixt.test"}
	}
	return out
}

// Wire is a domain as the API returns it.
type Wire struct {
	ID         string     `json:"id"`
	Object     string     `json:"object"`
	Mode       string     `json:"mode"`
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	DNSRecords []Record   `json:"dns_records"`
	VerifiedAt *time.Time `json:"verified_at"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// ToWire renders a domain for the API and for events.
func ToWire(d store.Domain) Wire {
	out := Wire{ID: d.ID, Object: "domain", Mode: d.Mode, Name: d.Name, Status: d.Status, DNSRecords: []Record{},
		VerifiedAt: d.VerifiedAt, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt}
	_ = json.Unmarshal(d.DnsRecords, &out.DNSRecords) // written by this package
	return out
}

// AcceptAll is a Provider for development: it registers nothing and
// reports every domain verified.
type AcceptAll struct{}

// Provision returns placeholder records.
func (AcceptAll) Provision(_ context.Context, name string) ([]Record, error) {
	return testRecords(name), nil
}

// Check reports the domain verified.
func (AcceptAll) Check(context.Context, string) (string, error) { return StatusVerified, nil }

// Remove does nothing.
func (AcceptAll) Remove(context.Context, string) error { return nil }
