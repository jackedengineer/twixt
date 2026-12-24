package api

import (
	"log/slog"
	"net/http"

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
	spent, err := q.LiveEmailSpendToday(ctx, projectID)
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
