package session_test

import (
	"context"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/db"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/ledger"
	"github.com/jackedengineer/twixt/internal/session"
	"github.com/jackedengineer/twixt/internal/store"
)

func connect(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	if err := db.Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// given counts the sign-up credits handed out so far. The test database
// keeps them between runs, so tests offer a number beyond this one.
func given(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM signup_credits").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// signUp signs a new person in and returns the wallet of their project.
func signUp(t *testing.T, pool *pgxpool.Pool, s *session.Service) (projectID string, available int64) {
	t.Helper()
	ctx := context.Background()
	_, sess, err := s.SignIn(ctx, id.New("user")+"@example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	projects, err := s.Projects(ctx, sess.UserID)
	if err != nil || len(projects) != 1 {
		t.Fatalf("projects = %d, err = %v", len(projects), err)
	}
	b, err := ledger.GetBalance(ctx, pool, projects[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	return projects[0].ID, b.Available
}

func TestTheFirstAccountsToSignUpStartWithCredit(t *testing.T) {
	pool := connect(t)
	ctx := context.Background()
	const credit = 50 * ledger.MicrosPerRupee
	s := session.New(pool, session.Options{SignupCreditMicros: credit, SignupCreditSlots: given(t, pool) + 2})

	first, got := signUp(t, pool, s)
	if got != credit {
		t.Fatalf("first account's wallet = %d, want %d", got, credit)
	}
	if _, got := signUp(t, pool, s); got != credit {
		t.Fatalf("second account's wallet = %d, want %d", got, credit)
	}
	if _, got := signUp(t, pool, s); got != 0 {
		t.Fatalf("an account after the credits ran out got %d", got)
	}

	// It is in the wallet's activity as a credit, with its event, and the
	// project can spend it at once.
	q := store.New(pool)
	rows, err := q.ListWalletActivity(ctx, store.ListWalletActivityParams{ProjectID: first, RowLimit: 10})
	if err != nil || len(rows) != 1 || rows[0].Kind != "credit" || rows[0].AmountMicros != credit {
		t.Fatalf("activity = %+v, err = %v", rows, err)
	}
	var events int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM events WHERE project_id = $1 AND type = 'balance.credited' AND mode = 'live'", first).Scan(&events); err != nil || events != 1 {
		t.Fatalf("balance.credited events = %d, err = %v", events, err)
	}
	proj, err := q.GetProjectSending(ctx, first)
	if err != nil || proj.SuspendedAt != nil {
		t.Fatalf("a new project is not live: %+v, err = %v", proj, err)
	}
}

func TestSigningInAgainAddsNoCredit(t *testing.T) {
	pool := connect(t)
	ctx := context.Background()
	const credit = 50 * ledger.MicrosPerRupee
	s := session.New(pool, session.Options{SignupCreditMicros: credit, SignupCreditSlots: given(t, pool) + 5})
	addr := id.New("user") + "@example.com"
	var userID string
	for range 3 {
		_, sess, err := s.SignIn(ctx, addr, "")
		if err != nil {
			t.Fatal(err)
		}
		userID = sess.UserID
	}
	projects, _ := s.Projects(ctx, userID)
	if b, err := ledger.GetBalance(ctx, pool, projects[0].ID); err != nil || b.Available != credit {
		t.Fatalf("wallet = %+v, err = %v", b, err)
	}
}

func TestSignUpsAtOnceCannotTakeMoreCreditsThanThereAre(t *testing.T) {
	pool := connect(t)
	const credit = 50 * ledger.MicrosPerRupee
	s := session.New(pool, session.Options{SignupCreditMicros: credit, SignupCreditSlots: given(t, pool) + 3})
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		credited int
	)
	for range 8 {
		wg.Go(func() {
			if _, got := signUp(t, pool, s); got == credit {
				mu.Lock()
				credited++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if credited != 3 {
		t.Fatalf("%d accounts were credited, want 3", credited)
	}
}

func TestNoCreditIsGivenUnlessConfigured(t *testing.T) {
	pool := connect(t)
	if _, got := signUp(t, pool, session.New(pool, session.Options{})); got != 0 {
		t.Fatalf("wallet = %d, want 0", got)
	}
}
