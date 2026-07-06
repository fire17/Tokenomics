package server

import (
	"net/http"
	"sort"
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/store"
)

// usageCostConfig is the price table cost is DERIVED from. It is loaded once from
// the embedded economics defaults (the same table the CLI uses); production may
// wire an override, but derivation — not collection — is the invariant (PRIV-001).
var usageCostConfig = func() config.Config {
	c, err := config.Default()
	if err != nil {
		return config.Config{}
	}
	return c
}()

// moneyAmount is a derived cost figure with its currency. It is COMPUTED
// server-side and is never a consented ReportField (PRIV-001, RES-8).
type moneyAmount struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

// modelUsage is one row of the fleet usage report: a model, its summed tokens
// across the consenting fleet, and the server-DERIVED cost for those tokens.
type modelUsage struct {
	Model        string      `json:"model"`
	InputTokens  int64       `json:"input_tokens"`
	OutputTokens int64       `json:"output_tokens"`
	TotalTokens  int64       `json:"total_tokens"`
	Cost         moneyAmount `json:"cost"`
}

// usageWindow is the reported-data span the roll-up covers (VAL-FLEET-030): the
// earliest→latest generated_at across the contributing consented reports. Omitted
// when no device contributes usage.
type usageWindow struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// topConsumer is one row of the fleet's top token consumers (VAL-FLEET-030). It
// is per-device data, so it is OMITTED for a read-only auditor (the per-dev PII
// carve-out, VAL-AUDIT-005). Cost is derived and omitted when unpriced.
type topConsumer struct {
	DevID       string       `json:"dev_id"`
	Name        string       `json:"name"`
	TotalTokens int64        `json:"total_tokens"`
	Cost        *moneyAmount `json:"cost,omitempty"`
}

// maxTopConsumers caps the pre-aggregated top-consumer list the dashboard renders.
const maxTopConsumers = 10

// usageReport is the GET /v1/fleet/usage body. TotalTokens + Cost are fleet
// aggregates; ByModel is the per-model breakdown. Window is the reported span and
// TopConsumers the biggest token users (omitted for auditors). Every cost figure
// is derived from consented usage tokens via config.CostUSD — the agent never
// sends a cost, and revoking `usage` consent removes that device's tokens (and
// thus its derived cost) from this response (PRIV-001).
type usageReport struct {
	TotalTokens  int64         `json:"total_tokens"`
	Cost         moneyAmount   `json:"cost"`
	ByModel      []modelUsage  `json:"by_model"`
	Window       *usageWindow  `json:"window,omitempty"`
	TopConsumers []topConsumer `json:"top_consumers,omitempty"`
}

// handleFleetUsage serves GET /v1/fleet/usage: it sums each consenting device's
// per-model usage tokens and DERIVES cost server-side via config.CostUSD (PRIV-001).
// A device that does not grant `usage` contributes no tokens (its usage was
// stripped at ingest / purged on revoke), so its cost never appears — proving the
// figure is derived from consented data, not collected.
func (s *Server) handleFleetUsage(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapReadFleet)
	if !ok {
		return
	}
	devs, err := s.store.Devs(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "device list failed")
		return
	}

	now := s.now()

	// Aggregate tokens per model, but ONLY from devices that currently grant usage.
	type agg struct{ u config.Usage }
	byModel := map[string]*agg{}
	// Per-device roll-up for the top-consumer list + reported window (VAL-FLEET-030).
	consumers := make([]topConsumer, 0, len(devs))
	var window *usageWindow
	for _, d := range devs {
		granted, err := s.store.HasConsent(r.Context(), d.DevID, store.ScopeUsage)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "consent lookup failed")
			return
		}
		if !granted {
			continue // no usage consent → contributes nothing (derivation, not collection)
		}
		rep, err := s.store.LatestReport(r.Context(), d.DevID)
		if err != nil {
			continue // no report yet
		}
		var devTokens int64
		var devCost float64
		var devPriced bool
		for _, row := range rep.Usage {
			a := byModel[row.Model]
			if a == nil {
				a = &agg{}
				byModel[row.Model] = a
			}
			a.u.InputTokens += row.InputTokens
			a.u.OutputTokens += row.OutputTokens
			a.u.CacheReadTokens += row.CacheReadTokens
			a.u.CacheWrite5mTokens += row.CacheWrite5mTokens
			a.u.CacheWrite1hTokens += row.CacheWrite1hTokens
			tokens := row.InputTokens + row.OutputTokens + row.CacheReadTokens +
				row.CacheWrite5mTokens + row.CacheWrite1hTokens
			devTokens += tokens
			u := config.Usage{
				InputTokens: row.InputTokens, OutputTokens: row.OutputTokens,
				CacheReadTokens: row.CacheReadTokens, CacheWrite5mTokens: row.CacheWrite5mTokens,
				CacheWrite1hTokens: row.CacheWrite1hTokens,
			}
			if c, cerr := usageCostConfig.CostUSD(row.Model, now, u, config.CostOptions{}); cerr == nil {
				devCost += c
				devPriced = true
			}
		}
		if devTokens == 0 {
			continue
		}
		// Track the reported window span (earliest→latest contributing report).
		if !rep.GeneratedAt.IsZero() {
			if window == nil {
				window = &usageWindow{From: rep.GeneratedAt, To: rep.GeneratedAt}
			} else {
				if rep.GeneratedAt.Before(window.From) {
					window.From = rep.GeneratedAt
				}
				if rep.GeneratedAt.After(window.To) {
					window.To = rep.GeneratedAt
				}
			}
		}
		c := topConsumer{DevID: d.DevID, Name: d.Name, TotalTokens: devTokens}
		if devPriced {
			c.Cost = &moneyAmount{Amount: devCost, Currency: "USD"}
		}
		consumers = append(consumers, c)
	}

	out := usageReport{Window: window}
	for model, a := range byModel {
		tokens := a.u.InputTokens + a.u.OutputTokens + a.u.CacheReadTokens +
			a.u.CacheWrite5mTokens + a.u.CacheWrite1hTokens
		// Cost is DERIVED here — never sent by the agent, never a ReportField.
		cost, cerr := usageCostConfig.CostUSD(model, now, a.u, config.CostOptions{})
		if cerr != nil {
			cost = 0 // unknown/unpriced model → no fabricated cost
		}
		out.ByModel = append(out.ByModel, modelUsage{
			Model:        model,
			InputTokens:  a.u.InputTokens,
			OutputTokens: a.u.OutputTokens,
			TotalTokens:  tokens,
			Cost:         moneyAmount{Amount: cost, Currency: "USD"},
		})
		out.TotalTokens += tokens
		out.Cost.Amount += cost
	}
	out.Cost.Currency = "USD"
	sort.Slice(out.ByModel, func(i, j int) bool { return out.ByModel[i].Model < out.ByModel[j].Model })

	// Top consumers are per-device data — surfaced to admins, OMITTED for a
	// read-only auditor (VAL-AUDIT-005 carve-out). Rank by tokens desc, dev_id as a
	// stable tiebreak, capped so the dashboard payload stays bounded.
	if !isAuditor(p) && len(consumers) > 0 {
		sort.Slice(consumers, func(i, j int) bool {
			if consumers[i].TotalTokens != consumers[j].TotalTokens {
				return consumers[i].TotalTokens > consumers[j].TotalTokens
			}
			return consumers[i].DevID < consumers[j].DevID
		})
		if len(consumers) > maxTopConsumers {
			consumers = consumers[:maxTopConsumers]
		}
		out.TopConsumers = consumers
	}

	writeJSON(w, r, http.StatusOK, out)
}
