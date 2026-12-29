// Package session signs people in to the dashboard.
//
// A session is a random token held in a browser cookie. Only the token's
// SHA-256 is stored, so the sessions table alone does not let anyone sign
// in. API keys identify programs; sessions identify people.
package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/internal/billing"
	"github.com/jackedengineer/twixt/internal/event"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/ledger"
	"github.com/jackedengineer/twixt/internal/project"
	"github.com/jackedengineer/twixt/internal/store"
)

// Lifetime is how long a session lasts. It is absolute: activity does not
// extend it.
const Lifetime = 30 * 24 * time.Hour

var (
	// ErrNoSession means the token is unknown or has expired.
	ErrNoSession = errors.New("session: no such session")
	// ErrNoProject means the project does not exist or the user cannot reach it.
	ErrNoProject = errors.New("session: no such project")
	// ErrInvalidEmail means the address cannot identify a user.
	ErrInvalidEmail = errors.New("session: invalid email")
)

// Session is a signed-in user.
type Session struct {
	ID        string
	UserID    string
	Email     string
	Name      string
	ExpiresAt time.Time
}

// Options configure a Service.
type Options struct {
	// SignupCreditMicros is put in the wallet of the first project of each
	// of the first SignupCreditSlots accounts to sign up. Zero of either
	// gives nothing.
	SignupCreditMicros int64
	SignupCreditSlots  int
}

// signupCredit is the ledger reference of the credit. A project has one.
const signupCredit = "signup_credit"

// Service manages users and their sessions.
type Service struct {
	pool *pgxpool.Pool
	opts Options
}

// New returns a Service backed by pool.
func New(pool *pgxpool.Pool, opts Options) *Service { return &Service{pool: pool, opts: opts} }

// SignIn starts a session for the user with this email, creating the user,
// and a first organization and project, if they are new. It returns the
// token to put in the cookie.
//
// It does not check that the caller owns the address. Callers must have
// established that already, for example through an identity provider.
func (s *Service) SignIn(ctx context.Context, email, name string) (token string, sess Session, err error) {
	return s.signIn(ctx, "", "", email, name)
}

// SignInWith starts a session for the person a provider identified. The
// provider must have verified the email.
//
// A provider account seen before signs in as the same user even if its
// email has changed. One seen for the first time joins the user who
// already has that email, or becomes a new user: both providers verify
// addresses, so owning the address at either is proof enough that it is
// the same person.
func (s *Service) SignInWith(ctx context.Context, provider, subject, email, name string) (token string, sess Session, err error) {
	if provider == "" || subject == "" {
		return "", Session{}, errors.New("session: provider and subject are required")
	}
	return s.signIn(ctx, provider, subject, email, name)
}

func (s *Service) signIn(ctx context.Context, provider, subject, email, name string) (token string, sess Session, err error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if addr, perr := mail.ParseAddress(email); perr != nil || addr.Address != email || len(email) > 254 {
		return "", Session{}, ErrInvalidEmail
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", Session{}, fmt.Errorf("session: generate token: %w", err)
	}
	token = base64.RawURLEncoding.EncodeToString(raw)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", Session{}, fmt.Errorf("session: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	q := store.New(tx)

	var user store.User
	known := false
	if provider != "" {
		user, err = q.GetUserByIdentity(ctx, store.GetUserByIdentityParams{Provider: provider, Subject: subject})
		switch {
		case err == nil:
			known = true
		case !errors.Is(err, pgx.ErrNoRows):
			return "", Session{}, fmt.Errorf("session: find identity: %w", err)
		}
	}
	if !known {
		if user, err = q.UpsertUser(ctx, store.UpsertUserParams{ID: id.New("usr"), Email: email, Name: name}); err != nil {
			return "", Session{}, fmt.Errorf("session: upsert user: %w", err)
		}
		if provider != "" {
			if err := q.AddUserIdentity(ctx, store.AddUserIdentityParams{Provider: provider, Subject: subject, UserID: user.ID}); err != nil {
				return "", Session{}, fmt.Errorf("session: add identity: %w", err)
			}
		}
	}
	if user.Name == "" && name != "" {
		if err := q.SetUserNameIfEmpty(ctx, store.SetUserNameIfEmptyParams{ID: user.ID, Name: name}); err != nil {
			return "", Session{}, fmt.Errorf("session: set name: %w", err)
		}
		user.Name = name
	}
	projects, err := q.ListProjectsForUser(ctx, user.ID)
	if err != nil {
		return "", Session{}, fmt.Errorf("session: list projects: %w", err)
	}
	if len(projects) == 0 {
		// Nobody should land in an empty dashboard.
		org, err := q.CreateOrganization(ctx, store.CreateOrganizationParams{ID: id.New("org"), Name: "Personal"})
		if err != nil {
			return "", Session{}, fmt.Errorf("session: create organization: %w", err)
		}
		if err := q.AddOrganizationMember(ctx, store.AddOrganizationMemberParams{OrganizationID: org.ID, UserID: user.ID}); err != nil {
			return "", Session{}, fmt.Errorf("session: add member: %w", err)
		}
		proj, err := q.CreateProject(ctx, store.CreateProjectParams{ID: id.New("proj"), OrganizationID: org.ID, Name: project.DefaultName})
		if err != nil {
			return "", Session{}, fmt.Errorf("session: create project: %w", err)
		}
		if err := s.creditSignup(ctx, tx, user.ID, proj.ID); err != nil {
			return "", Session{}, err
		}
	}
	sess = Session{ID: id.New("ses"), UserID: user.ID, Email: user.Email, Name: user.Name, ExpiresAt: time.Now().Add(Lifetime)}
	if err := q.CreateSession(ctx, store.CreateSessionParams{ID: sess.ID, TokenHash: hash(token), UserID: user.ID, ExpiresAt: sess.ExpiresAt}); err != nil {
		return "", Session{}, fmt.Errorf("session: create: %w", err)
	}
	return token, sess, tx.Commit(ctx)
}

// creditSignup gives a new account's first project the sign-up credit,
// while there are any left. It is part of the sign-up's transaction: the
// account and its credit exist together or not at all.
func (s *Service) creditSignup(ctx context.Context, tx pgx.Tx, userID, projectID string) error {
	if s.opts.SignupCreditMicros <= 0 || s.opts.SignupCreditSlots <= 0 {
		return nil
	}
	q := store.New(tx)
	if err := q.LockSignupCredits(ctx); err != nil {
		return fmt.Errorf("session: lock sign-up credits: %w", err)
	}
	_, err := q.ClaimSignupCredit(ctx, store.ClaimSignupCreditParams{
		ProjectID: projectID, UserID: userID, AmountMicros: s.opts.SignupCreditMicros, Slots: int64(s.opts.SignupCreditSlots),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // all given
	}
	if err != nil {
		return fmt.Errorf("session: claim sign-up credit: %w", err)
	}
	if err := ledger.Credit(ctx, tx, projectID, s.opts.SignupCreditMicros, signupCredit); err != nil {
		return fmt.Errorf("session: credit wallet: %w", err)
	}
	return billing.Announce(ctx, q, projectID, event.BalanceCredited, "credit", signupCredit)
}

// Lookup returns the session a cookie token belongs to.
func (s *Service) Lookup(ctx context.Context, token string) (Session, error) {
	if token == "" {
		return Session{}, ErrNoSession
	}
	row, err := store.New(s.pool).GetSessionByHash(ctx, hash(token))
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNoSession
	}
	if err != nil {
		return Session{}, fmt.Errorf("session: lookup: %w", err)
	}
	return Session{ID: row.ID, UserID: row.UserID, Email: row.Email, Name: row.Name, ExpiresAt: row.ExpiresAt}, nil
}

// End signs a session out. Ending one that does not exist is not an error.
func (s *Service) End(ctx context.Context, token string) error {
	return store.New(s.pool).DeleteSessionByHash(ctx, hash(token))
}

// Projects lists the projects a user can reach.
func (s *Service) Projects(ctx context.Context, userID string) ([]store.Project, error) {
	return store.New(s.pool).ListProjectsForUser(ctx, userID)
}

// Project returns a project if the user can reach it.
func (s *Service) Project(ctx context.Context, userID, projectID string) (store.Project, error) {
	p, err := store.New(s.pool).GetProjectForUser(ctx, store.GetProjectForUserParams{ID: projectID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNoProject
	}
	return p, err
}

// RenameProject renames a project if the user can reach it. The name must
// already have passed project.CleanName.
func (s *Service) RenameProject(ctx context.Context, userID, projectID, name string) (store.Project, error) {
	p, err := store.New(s.pool).RenameProjectForUser(ctx, store.RenameProjectForUserParams{Name: name, ID: projectID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNoProject
	}
	return p, err
}

func hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
