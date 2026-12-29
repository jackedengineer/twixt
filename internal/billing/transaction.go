package billing

import (
	"context"
	"fmt"
	"time"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/event"
	"github.com/jackedengineer/twixt/internal/money"
	"github.com/jackedengineer/twixt/internal/store"
)

// Transaction is one line of wallet activity as the API returns it.
type Transaction struct {
	ID        string       `json:"id"`
	Object    string       `json:"object"`
	Type      string       `json:"type"`
	Amount    money.Amount `json:"amount"`
	Reference string       `json:"reference"`
	CreatedAt time.Time    `json:"created_at"`
}

// TransactionOf builds the API's form of a wallet movement.
func TransactionOf(t store.GetWalletTransactionRow) Transaction {
	typ := t.Kind
	if typ == "settle" {
		typ = "charge"
	}
	return Transaction{ID: t.ID, Object: "balance_transaction", Type: typ, Amount: money.FromMicros(t.AmountMicros), Reference: t.Reference, CreatedAt: t.CreatedAt}
}

// Announce records the event for a wallet movement made in q's transaction.
// The wallet holds real money, so its events are live ones.
func Announce(ctx context.Context, q *store.Queries, projectID, eventType, kind, reference string) error {
	row, err := q.GetWalletTransaction(ctx, store.GetWalletTransactionParams{ProjectID: projectID, Kind: kind, Reference: reference})
	if err != nil {
		return fmt.Errorf("billing: read %s: %w", kind, err)
	}
	return event.Record(ctx, q, auth.Principal{ProjectID: projectID, Mode: apikey.Live}, event.New{
		Type: eventType, ObjectType: "balance_transaction", ObjectID: row.ID, Snapshot: TransactionOf(row),
	})
}
