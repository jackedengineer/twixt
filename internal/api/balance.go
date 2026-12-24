package api

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/ledger"
	"github.com/jackedengineer/twixt/internal/money"
	"github.com/jackedengineer/twixt/internal/store"
)

type balance struct {
	q   *store.Queries
	log *slog.Logger
}

type balanceJSON struct {
	Object          string       `json:"object"`
	Available       money.Amount `json:"available"`
	Reserved        money.Amount `json:"reserved"`
	DailySpendLimit money.Amount `json:"daily_spend_limit"`
	SpentToday      money.Amount `json:"spent_today"`
	Live            bool         `json:"live"`
}

// get returns the project's wallet. A project has one wallet whichever
// mode the key is for; test mode never moves it.
func (h balance) get(w http.ResponseWriter, r *http.Request) {
	ctx, projectID := r.Context(), scope(r).ProjectID
	q := h.q
	b, err := ledger.BalanceOf(ctx, q, projectID)
	if err != nil {
		writeInternalError(w, r, h.log, "balance read failed", err)
		return
	}
	proj, err := q.GetProjectSending(ctx, projectID)
	if err != nil {
		writeInternalError(w, r, h.log, "balance read failed", err)
		return
	}
	spent, err := q.LiveSpendToday(ctx, projectID)
	if err != nil {
		writeInternalError(w, r, h.log, "balance read failed", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, balanceJSON{
		Object: "balance", Available: money.FromMicros(b.Available), Reserved: money.FromMicros(b.Reserved),
		DailySpendLimit: money.FromMicros(proj.DailySpendCapMicros), SpentToday: money.FromMicros(spent),
		Live: proj.LiveEnabledAt != nil,
	})
}

type balanceTransactionJSON struct {
	ID        string       `json:"id"`
	Object    string       `json:"object"`
	Type      string       `json:"type"`
	Amount    money.Amount `json:"amount"`
	Reference string       `json:"reference"`
	CreatedAt time.Time    `json:"created_at"`
}

// transactions lists money added to the wallet and charged from it. Like
// the balance, it is the project's, whichever mode the key is for.
func (h balance) transactions(w http.ResponseWriter, r *http.Request) {
	limit, ok := pageLimit(w, r)
	if !ok {
		return
	}
	ctx, projectID := r.Context(), scope(r).ProjectID
	args := store.ListWalletActivityParams{ProjectID: projectID, RowLimit: int32(limit) + 1} //nolint:gosec // pageLimit caps it at 100
	if after := r.URL.Query().Get("starting_after"); after != "" {
		at, err := h.q.GetWalletActivityCursor(ctx, store.GetWalletActivityCursorParams{ID: after, ProjectID: projectID})
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, r, invalidParam("starting_after", "starting_after does not match a transaction in this project.", "Pass the id of the last transaction from the previous page."))
			return
		}
		if err != nil {
			writeInternalError(w, r, h.log, "wallet activity read failed", err)
			return
		}
		args.AfterCreatedAt, args.AfterID = &at, &after
	}
	rows, err := h.q.ListWalletActivity(ctx, args)
	if err != nil {
		writeInternalError(w, r, h.log, "wallet activity read failed", err)
		return
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	data := make([]balanceTransactionJSON, len(rows))
	for i, t := range rows {
		typ := "top_up"
		if t.Kind == "settle" {
			typ = "charge"
		}
		data[i] = balanceTransactionJSON{ID: t.ID, Object: "balance_transaction", Type: typ, Amount: money.FromMicros(t.AmountMicros), Reference: t.Reference, CreatedAt: t.CreatedAt}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data, "has_more": hasMore})
}
