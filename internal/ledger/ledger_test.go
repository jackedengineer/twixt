package ledger_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/db"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/ledger"
	"github.com/jackedengineer/twixt/internal/store"
)

const rupee = ledger.MicrosPerRupee

type fixture struct {
	t    *testing.T
	pool *pgxpool.Pool
}

func newFixture(t *testing.T) *fixture {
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
	return &fixture{t: t, pool: pool}
}

func (f *fixture) project() string {
	f.t.Helper()
	ctx := context.Background()
	q := store.New(f.pool)
	org, err := q.CreateOrganization(ctx, store.CreateOrganizationParams{ID: id.New("org"), Name: "Test org"})
	if err != nil {
		f.t.Fatal(err)
	}
	proj, err := q.CreateProject(ctx, store.CreateProjectParams{ID: id.New("proj"), OrganizationID: org.ID, Name: "Test project"})
	if err != nil {
		f.t.Fatal(err)
	}
	return proj.ID
}

// do runs fn in its own committed transaction, as a handler would.
func (f *fixture) do(fn func(tx pgx.Tx) error) error {
	ctx := context.Background()
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (f *fixture) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) topUp(project string, amount int64) {
	f.t.Helper()
	f.must(f.do(func(tx pgx.Tx) error {
		return ledger.TopUp(context.Background(), tx, project, amount, id.New("pay"))
	}))
}

func (f *fixture) wantBalance(project string, available, reserved int64) {
	f.t.Helper()
	got, err := ledger.GetBalance(context.Background(), f.pool, project)
	f.must(err)
	if got.Available != available || got.Reserved != reserved {
		f.t.Errorf("balance = %+v, want available %d reserved %d", got, available, reserved)
	}
}

// The whole ledger must always sum to zero: money is moved, never made.
func (f *fixture) wantLedgerBalanced() {
	f.t.Helper()
	total, err := store.New(f.pool).SumLedgerEntries(context.Background())
	f.must(err)
	if total != 0 {
		f.t.Errorf("ledger entries sum to %d, want 0", total)
	}
}

func TestTopUpThenReserveThenSettle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p := f.project()
	f.wantBalance(p, 0, 0)

	f.topUp(p, 100*rupee)
	f.wantBalance(p, 100*rupee, 0)

	ref := id.New("msg")
	f.must(f.do(func(tx pgx.Tx) error { return ledger.Reserve(ctx, tx, p, rupee/4, ref) }))
	f.wantBalance(p, 100*rupee-rupee/4, rupee/4)

	f.must(f.do(func(tx pgx.Tx) error { return ledger.Settle(ctx, tx, p, ref) }))
	f.wantBalance(p, 100*rupee-rupee/4, 0)
	f.wantLedgerBalanced()
}

func TestReleaseReturnsTheMoney(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p := f.project()
	f.topUp(p, 10*rupee)
	ref := id.New("msg")

	f.must(f.do(func(tx pgx.Tx) error { return ledger.Reserve(ctx, tx, p, 3*rupee, ref) }))
	f.must(f.do(func(tx pgx.Tx) error { return ledger.Release(ctx, tx, p, ref) }))
	f.wantBalance(p, 10*rupee, 0)
	f.wantLedgerBalanced()
}

func TestEveryMovementIsIdempotentOnItsReference(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p := f.project()
	pay, msg := id.New("pay"), id.New("msg")

	for range 3 {
		f.must(f.do(func(tx pgx.Tx) error { return ledger.TopUp(ctx, tx, p, 10*rupee, pay) }))
	}
	f.wantBalance(p, 10*rupee, 0)

	for range 3 {
		f.must(f.do(func(tx pgx.Tx) error { return ledger.Reserve(ctx, tx, p, 4*rupee, msg) }))
	}
	f.wantBalance(p, 6*rupee, 4*rupee)

	for range 3 {
		f.must(f.do(func(tx pgx.Tx) error { return ledger.Settle(ctx, tx, p, msg) }))
	}
	f.wantBalance(p, 6*rupee, 0)
	f.wantLedgerBalanced()
}

func TestReserveBeyondTheBalanceIsRefused(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p := f.project()
	f.topUp(p, rupee)

	// The refusal must not poison the caller's transaction: a handler still
	// needs to record why the message was rejected.
	err := f.do(func(tx pgx.Tx) error {
		if err := ledger.Reserve(ctx, tx, p, rupee+1, id.New("msg")); !errors.Is(err, ledger.ErrInsufficientFunds) {
			t.Errorf("Reserve = %v, want ErrInsufficientFunds", err)
		}
		return ledger.Reserve(ctx, tx, p, rupee, id.New("msg"))
	})
	f.must(err)
	f.wantBalance(p, 0, rupee)

	if err := f.do(func(tx pgx.Tx) error { return ledger.Reserve(ctx, tx, p, 1, id.New("msg")) }); !errors.Is(err, ledger.ErrInsufficientFunds) {
		t.Errorf("Reserve on an empty wallet = %v, want ErrInsufficientFunds", err)
	}
	if err := f.do(func(tx pgx.Tx) error { return ledger.Reserve(ctx, tx, f.project(), 1, id.New("msg")) }); !errors.Is(err, ledger.ErrInsufficientFunds) {
		t.Errorf("Reserve for a project that never topped up = %v, want ErrInsufficientFunds", err)
	}
	f.wantLedgerBalanced()
}

func TestConcurrentReservesNeverOverspend(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p := f.project()
	const funded, attempts = 10, 40
	f.topUp(p, funded*rupee)

	var ok, refused atomic.Int64
	var wg sync.WaitGroup
	for range attempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := f.do(func(tx pgx.Tx) error { return ledger.Reserve(ctx, tx, p, rupee, id.New("msg")) })
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, ledger.ErrInsufficientFunds):
				refused.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()

	if ok.Load() != funded || refused.Load() != attempts-funded {
		t.Errorf("succeeded=%d refused=%d, want %d and %d", ok.Load(), refused.Load(), funded, attempts-funded)
	}
	f.wantBalance(p, 0, funded*rupee)
	f.wantLedgerBalanced()
}

func TestAReservationIsResolvedExactlyOnce(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p := f.project()
	f.topUp(p, 10*rupee)

	settled, released := id.New("msg"), id.New("msg")
	f.must(f.do(func(tx pgx.Tx) error { return ledger.Reserve(ctx, tx, p, rupee, settled) }))
	f.must(f.do(func(tx pgx.Tx) error { return ledger.Reserve(ctx, tx, p, rupee, released) }))
	f.must(f.do(func(tx pgx.Tx) error { return ledger.Settle(ctx, tx, p, settled) }))
	f.must(f.do(func(tx pgx.Tx) error { return ledger.Release(ctx, tx, p, released) }))

	if err := f.do(func(tx pgx.Tx) error { return ledger.Release(ctx, tx, p, settled) }); !errors.Is(err, ledger.ErrAlreadyResolved) {
		t.Errorf("Release after Settle = %v, want ErrAlreadyResolved", err)
	}
	if err := f.do(func(tx pgx.Tx) error { return ledger.Settle(ctx, tx, p, released) }); !errors.Is(err, ledger.ErrAlreadyResolved) {
		t.Errorf("Settle after Release = %v, want ErrAlreadyResolved", err)
	}
	f.wantBalance(p, 9*rupee, 0)
	f.wantLedgerBalanced()
}

func TestSettleAndReleaseRacingResolveOnce(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p := f.project()
	f.topUp(p, 100*rupee)

	for range 20 {
		ref := id.New("msg")
		f.must(f.do(func(tx pgx.Tx) error { return ledger.Reserve(ctx, tx, p, rupee, ref) }))

		errs := make([]error, 2)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			errs[0] = f.do(func(tx pgx.Tx) error { return ledger.Settle(ctx, tx, p, ref) })
		}()
		go func() {
			defer wg.Done()
			errs[1] = f.do(func(tx pgx.Tx) error { return ledger.Release(ctx, tx, p, ref) })
		}()
		wg.Wait()

		won := 0
		for _, err := range errs {
			switch {
			case err == nil:
				won++
			case !errors.Is(err, ledger.ErrAlreadyResolved):
				t.Fatalf("unexpected error: %v", err)
			}
		}
		if won != 1 {
			t.Fatalf("%d of settle/release succeeded, want exactly 1", won)
		}
	}
	got, err := ledger.GetBalance(ctx, f.pool, p)
	f.must(err)
	if got.Reserved != 0 {
		t.Errorf("reserved = %d after every reservation was resolved, want 0", got.Reserved)
	}
	f.wantLedgerBalanced()
}

func TestOneProjectCannotResolveAnothersReservation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	mine, theirs := f.project(), f.project()
	f.topUp(mine, 10*rupee)
	f.topUp(theirs, 10*rupee)
	ref := id.New("msg")
	f.must(f.do(func(tx pgx.Tx) error { return ledger.Reserve(ctx, tx, mine, rupee, ref) }))

	for name, fn := range map[string]func(context.Context, pgx.Tx, string, string) error{"Settle": ledger.Settle, "Release": ledger.Release} {
		if err := f.do(func(tx pgx.Tx) error { return fn(ctx, tx, theirs, ref) }); !errors.Is(err, ledger.ErrNoReservation) {
			t.Errorf("%s by another project = %v, want ErrNoReservation", name, err)
		}
	}
	f.wantBalance(mine, 9*rupee, rupee)
	f.wantBalance(theirs, 10*rupee, 0)

	if err := f.do(func(tx pgx.Tx) error { return ledger.Settle(ctx, tx, mine, "msg_never_reserved") }); !errors.Is(err, ledger.ErrNoReservation) {
		t.Errorf("Settle of an unknown reference = %v, want ErrNoReservation", err)
	}
}

// A reference is only meaningful within its project. If two projects ever
// used the same one, neither may be treated as a replay of the other.
func TestTheSameReferenceInTwoProjectsIsIndependent(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a, b := f.project(), f.project()
	f.topUp(a, 10*rupee)
	f.topUp(b, 10*rupee)
	ref := id.New("msg")

	f.must(f.do(func(tx pgx.Tx) error { return ledger.Reserve(ctx, tx, a, rupee, ref) }))
	f.must(f.do(func(tx pgx.Tx) error { return ledger.Reserve(ctx, tx, b, 2*rupee, ref) }))
	f.wantBalance(a, 9*rupee, rupee)
	f.wantBalance(b, 8*rupee, 2*rupee)

	f.must(f.do(func(tx pgx.Tx) error { return ledger.Settle(ctx, tx, a, ref) }))
	f.must(f.do(func(tx pgx.Tx) error { return ledger.Release(ctx, tx, b, ref) }))
	f.wantBalance(a, 9*rupee, 0)
	f.wantBalance(b, 10*rupee, 0)
	f.wantLedgerBalanced()
}

func TestNonPositiveAmountsAreRejected(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p := f.project()
	for _, amount := range []int64{0, -1} {
		if err := f.do(func(tx pgx.Tx) error { return ledger.TopUp(ctx, tx, p, amount, id.New("pay")) }); !errors.Is(err, ledger.ErrInvalidAmount) {
			t.Errorf("TopUp(%d) = %v, want ErrInvalidAmount", amount, err)
		}
		if err := f.do(func(tx pgx.Tx) error { return ledger.Reserve(ctx, tx, p, amount, id.New("msg")) }); !errors.Is(err, ledger.ErrInvalidAmount) {
			t.Errorf("Reserve(%d) = %v, want ErrInvalidAmount", amount, err)
		}
	}
}

func TestAMovementRollsBackWithTheCallersTransaction(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p := f.project()
	f.topUp(p, 10*rupee)

	failed := errors.New("the handler failed after reserving")
	err := f.do(func(tx pgx.Tx) error {
		if err := ledger.Reserve(ctx, tx, p, rupee, id.New("msg")); err != nil {
			return err
		}
		return failed
	})
	if !errors.Is(err, failed) {
		t.Fatalf("got %v", err)
	}
	f.wantBalance(p, 10*rupee, 0)
}

// These bypass the package on purpose: the database itself must refuse to
// let any code path break the ledger.
func TestTheDatabaseEnforcesTheInvariants(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p := f.project()
	f.topUp(p, 10*rupee)

	var wallet string
	f.must(f.pool.QueryRow(ctx, `SELECT id FROM ledger_accounts WHERE project_id = $1 AND kind = 'wallet'`, p).Scan(&wallet))

	t.Run("unbalanced transaction cannot commit", func(t *testing.T) {
		err := f.do(func(tx pgx.Tx) error {
			txn := id.New("ltxn")
			if _, err := tx.Exec(ctx, `INSERT INTO ledger_transactions (id, project_id, kind, reference) VALUES ($1, $2, 'top_up', $3)`, txn, p, id.New("pay")); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO ledger_entries (transaction_id, account_id, amount_micros) VALUES ($1, $2, $3)`, txn, wallet, 5*rupee)
			return err
		})
		if err == nil || !strings.Contains(err.Error(), "unbalanced") {
			t.Errorf("minting money = %v, want an unbalanced-transaction error", err)
		}
		f.wantBalance(p, 10*rupee, 0)
	})

	for name, sql := range map[string]string{
		"entries cannot be updated":      `UPDATE ledger_entries SET amount_micros = amount_micros * 2 WHERE account_id = $1`,
		"entries cannot be deleted":      `DELETE FROM ledger_entries WHERE account_id = $1`,
		"transactions cannot be deleted": `DELETE FROM ledger_transactions WHERE project_id = (SELECT project_id FROM ledger_accounts WHERE id = $1)`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := f.pool.Exec(ctx, sql, wallet); err == nil || !strings.Contains(err.Error(), "append-only") {
				t.Errorf("got %v, want an append-only error", err)
			}
		})
	}

	t.Run("a wallet cannot be driven negative", func(t *testing.T) {
		if _, err := f.pool.Exec(ctx, `UPDATE ledger_accounts SET balance_micros = -1 WHERE id = $1`, wallet); err == nil || !strings.Contains(err.Error(), "ledger_accounts_no_overdraft") {
			t.Errorf("got %v, want an overdraft violation", err)
		}
	})
	f.wantLedgerBalanced()
}
