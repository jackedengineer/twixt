package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/jackedengineer/twixt/internal/billing"
	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/store"
)

type balance struct {
	q   *store.Queries
	log *slog.Logger
}

// get returns the project's wallet. A project has one wallet whichever
// mode the key is for; test mode never moves it.
func (h balance) get(w http.ResponseWriter, r *http.Request) {
	ctx, projectID := r.Context(), scope(r).ProjectID
	b, err := billing.BalanceOf(ctx, h.q, projectID)
	if err != nil {
		writeInternalError(w, r, h.log, "balance read failed", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, b)
}

// transactions lists money added to, charged from and refunded from the wallet. Like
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
	data := make([]billing.Transaction, len(rows))
	for i, t := range rows {
		data[i] = billing.TransactionOf(store.GetWalletTransactionRow(t))
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data, "has_more": hasMore})
}
