package server

import (
	"context"
	"math"
	"sort"
	"time"

	"tokenomics/internal/store"
)

// EventFleetSummary carries the refreshed cold-load `summary` block over the
// admin SSE stream whenever a summary-affecting change lands (report ingest,
// dev revoke, consent revoke). The SPA renders it VERBATIM — the client never
// recomputes the aggregate (RES-3b, VAL-FLEET-005).
const EventFleetSummary = "fleet-summary"

// priorPeriod is the lookback window for `aggregate_multiplier_prior`: the
// prior figure is computed from each dev's newest report OLDER than this
// window. When no dev has such a report the field is OMITTED and the hero
// shows no delta sub-claim (honest-empty, VAL-FLEET-007).
const priorPeriod = 24 * time.Hour

// reportHistory is the optional store capability the prior-period baseline
// needs. Memory implements it; a backend that does not simply ships no
// `aggregate_multiplier_prior` (omitted, never fabricated).
type reportHistory interface {
	LatestReportBefore(ctx context.Context, devID string, cutoff time.Time) (store.Report, error)
}

// applyError is one per-rec apply failure surfaced on a fleet row (red corner
// badge + DevDrawer detail). Msg is the ReconcileBrief's RecOutcome.Err —
// secret-free by that type's contract.
type applyError struct {
	RecID string `json:"rec_id"`
	Msg   string `json:"msg"`
}

// consentInfo is the per-dev consent block on a fleet row: the currently
// granted scopes plus the enumerated lifecycle status
// granted|revoked|pending|purged (P18). The SPA decodes any OTHER value
// fail-closed to revoked (P20, VAL-FLEET-014).
type consentInfo struct {
	Scopes []string `json:"scopes"`
	Status string   `json:"status"`
}

// devDerived is the report/consent/desired-state projection of one dev that
// the fleet row, the SSE tile patch, and the summary aggregation all share —
// one derivation, three consumers.
type devDerived struct {
	Consents     consentInfo
	Multiplier   float64 // 0 = absent (no report / no economics consent) — never fabricated
	Tokens       int64   // usage-consented token weight (0 = none)
	ActiveRecs   []string
	AppliedRev   string
	DesiredRev   string
	Drift        bool
	ApplyErrors  []applyError
	LastReportAt string
}

// deriveConsent folds a dev's consent rows into the enumerated lifecycle:
// any live grant → granted; else any revoked row → purged when every revoked
// row carries the purge proof, revoked otherwise; no rows at all → pending.
func deriveConsent(consents []store.Consent) consentInfo {
	granted := []string{}
	anyRevoked := false
	allPurged := true
	for _, c := range consents {
		if c.Granted() {
			granted = append(granted, c.Scope)
			continue
		}
		anyRevoked = true
		if c.PurgeCompletedAt == nil {
			allPurged = false
		}
	}
	sort.Strings(granted)
	switch {
	case len(granted) > 0:
		return consentInfo{Scopes: granted, Status: "granted"}
	case anyRevoked && allPurged:
		return consentInfo{Scopes: granted, Status: "purged"}
	case anyRevoked:
		return consentInfo{Scopes: granted, Status: "revoked"}
	default:
		return consentInfo{Scopes: granted, Status: "pending"}
	}
}

// deriveDev computes the shared projection for one dev. Store errors degrade
// to absent fields ("unknown", never fabricated — P13); they are not fatal to
// the feed.
func (s *Server) deriveDev(ctx context.Context, d store.Dev) devDerived {
	out := devDerived{}
	consents, err := s.store.Consents(ctx, d.DevID)
	if err == nil {
		out.Consents = deriveConsent(consents)
	} else {
		out.Consents = consentInfo{Scopes: []string{}, Status: "pending"}
	}

	if desired, _, err := s.store.Desired(ctx, d.DevID); err == nil {
		out.DesiredRev = desired.Rev
	}

	rep, err := s.store.LatestReport(ctx, d.DevID)
	if err != nil {
		return out
	}
	out.LastReportAt = rep.GeneratedAt.UTC().Format(time.RFC3339)
	out.AppliedRev = rep.Rev
	if rep.Reconcile != nil {
		if rep.Reconcile.AppliedRev != "" {
			out.AppliedRev = rep.Reconcile.AppliedRev
		}
		for _, rec := range rep.Reconcile.PerRec {
			if rec.Detected {
				out.ActiveRecs = append(out.ActiveRecs, rec.ID)
			}
			if rec.Err != "" {
				out.ApplyErrors = append(out.ApplyErrors, applyError{RecID: rec.ID, Msg: rec.Err})
			}
		}
	}
	out.Drift = out.AppliedRev != "" && out.DesiredRev != "" && out.AppliedRev != out.DesiredRev

	// The tile multiplier is economics-consent-gated: revoked consent means the
	// row shows NO metric (off-state), not a stale one (P18, VAL-FLEET-013).
	if econ, err := s.store.HasConsent(ctx, d.DevID, store.ScopeEconomics); err == nil && econ &&
		out.Consents.Status == "granted" && rep.EffCurrent > 0 {
		out.Multiplier = rep.EffCurrent
	}
	// Usage rows only exist under usage consent (ingest-gated, purge-erased), so
	// summing them is consent-honest by construction.
	for _, u := range rep.Usage {
		out.Tokens += u.InputTokens + u.OutputTokens + u.CacheReadTokens +
			u.CacheWrite5mTokens + u.CacheWrite1hTokens
	}
	return out
}

// fleetSummary is the cold-load `summary` block on the FIRST /v1/fleet page
// (RES-3b). AggregateMultiplier is the ABSOLUTE current-fleet figure — the
// token-weighted geometric mean of current per-dev multipliers — and is a
// DIFFERENT value from the edit→preview FleetDelta ratio; the two must never
// cross (VAL-FLEET-005/008). It is null (rendered "—", never ×1) when no dev
// contributes (VAL-FLEET-006).
type fleetSummary struct {
	AggregateMultiplier      *float64 `json:"aggregate_multiplier"`
	AggregateMultiplierPrior *float64 `json:"aggregate_multiplier_prior,omitempty"`
	AggregateDevs            int      `json:"aggregate_devs"`
	// Devs is the ROSTER size — every device in the fleet, whatever its status
	// or consent. It is the only honest denominator for the status counters
	// below (Online/Stale/Revoked/OnLatest/Drift/Pending/ApplyErrors all count
	// over the whole roster). AggregateDevs is NOT: it counts only the devices
	// that carry a consented multiplier and so weight the aggregate, which is a
	// strictly narrower set — dividing a roster-wide count by it reads as
	// "1450% online" (VAL-FLEET-033). Additive + forward-tolerant: an older
	// client that ignores this field is unaffected.
	Devs              int     `json:"devs"`
	Online            int     `json:"online"`
	Revoked           int     `json:"revoked"`
	Stale             int     `json:"stale"`
	OnLatest          int     `json:"on_latest"`
	Drift             int     `json:"drift"`
	Pending           int     `json:"pending"`
	PendingRolloutPct float64 `json:"pending_rollout_pct"`
	ApplyErrors       int     `json:"apply_errors"`
	Freeze            bool    `json:"freeze"`
}

// aggregateIncluded reports whether a dev contributes to the aggregate: it
// must be active, consent-granted, and carry a real (economics-consented)
// multiplier. Revoked devs and consent-revoked devs are excluded from the
// weighting (VAL-FLEET-011/013).
func aggregateIncluded(d store.Dev, dd devDerived) bool {
	return d.Status == "active" && dd.Consents.Status == "granted" && dd.Multiplier > 0
}

// geoMean computes the token-weighted geometric mean exp(Σ w·ln m / Σ w).
// Weight is the dev's consented token volume, defaulting to 1 so a dev
// without usage consent still counts equally rather than being dropped.
func geoMean(ms []float64, ws []int64) (float64, bool) {
	var sumW, sumWL float64
	for i, m := range ms {
		if m <= 0 {
			continue
		}
		w := float64(ws[i])
		if w <= 0 {
			w = 1
		}
		sumW += w
		sumWL += w * math.Log(m)
	}
	if sumW == 0 {
		return 0, false
	}
	return math.Exp(sumWL / sumW), true
}

// buildFleetSummary computes the summary block over the WHOLE fleet (never
// just the page window). derived must hold every dev's projection.
func (s *Server) buildFleetSummary(ctx context.Context, devs []store.Dev, derived map[string]devDerived) fleetSummary {
	sum := fleetSummary{Devs: len(devs)}
	var ms []float64
	var ws []int64
	var priorMs []float64
	var priorWs []int64
	hist, hasHistory := s.store.(reportHistory)
	cutoff := s.now().Add(-priorPeriod)

	for _, d := range devs {
		dd := derived[d.DevID]
		switch d.Status {
		case "active":
			sum.Online++
		case "revoked", "deprovisioned":
			sum.Revoked++
		case "stale":
			sum.Stale++
		}
		if len(dd.ApplyErrors) > 0 {
			sum.ApplyErrors++
		}
		if d.Status == "active" && dd.DesiredRev != "" {
			if dd.AppliedRev == dd.DesiredRev && dd.AppliedRev != "" {
				sum.OnLatest++
			} else {
				sum.Pending++
				if dd.Drift {
					sum.Drift++
				}
			}
		}
		if !aggregateIncluded(d, dd) {
			continue
		}
		ms = append(ms, dd.Multiplier)
		ws = append(ws, dd.Tokens)
		if hasHistory {
			if prior, err := hist.LatestReportBefore(ctx, d.DevID, cutoff); err == nil && prior.EffCurrent > 0 {
				var pw int64
				for _, u := range prior.Usage {
					pw += u.InputTokens + u.OutputTokens + u.CacheReadTokens +
						u.CacheWrite5mTokens + u.CacheWrite1hTokens
				}
				priorMs = append(priorMs, prior.EffCurrent)
				priorWs = append(priorWs, pw)
			}
		}
	}

	if agg, ok := geoMean(ms, ws); ok {
		sum.AggregateMultiplier = &agg
		sum.AggregateDevs = len(ms)
	}
	if prior, ok := geoMean(priorMs, priorWs); ok {
		sum.AggregateMultiplierPrior = &prior
	}
	if eligible := sum.OnLatest + sum.Pending; eligible > 0 {
		sum.PendingRolloutPct = math.Round(1000*float64(sum.Pending)/float64(eligible)) / 10
	}
	sum.Freeze = s.freezeActive()
	return sum
}

// ---- freeze state (summary KPI source) -------------------------------------

// setFreeze records the active freeze window so the cold-load summary can
// report the kill-switch state (VAL-FLEET-009). Called from issueFreeze (the
// four-eyes co-sign path — the only real producer).
func (s *Server) setFreeze(until time.Time) {
	s.freezeMu.Lock()
	s.freezeUntil = until
	s.freezeMu.Unlock()
}

// freezeActive reports whether an issued freeze window is still open.
func (s *Server) freezeActive() bool {
	s.freezeMu.Lock()
	defer s.freezeMu.Unlock()
	return !s.freezeUntil.IsZero() && s.now().Before(s.freezeUntil)
}

// ---- live propagation (production SSE emitters) ------------------------------

// tilePatch is the broadcast-safe subset of a fleet row: it deliberately
// carries NO hostname (that field is per-principal consent/carve-out gated at
// read time; an SSE broadcast has no principal, so PII never rides it).
type tilePatch struct {
	Status       string       `json:"status,omitempty"`
	AgentVer     string       `json:"agent_ver,omitempty"`
	CLIVer       string       `json:"cli_ver,omitempty"`
	TeamID       string       `json:"team_id,omitempty"`
	LastSeen     string       `json:"last_seen,omitempty"`
	Consents     *consentInfo `json:"consents,omitempty"`
	Multiplier   *float64     `json:"multiplier_effective,omitempty"`
	Tokens30d    int64        `json:"tokens_30d,omitempty"`
	ActiveRecs   []string     `json:"active_recs,omitempty"`
	AppliedRev   string       `json:"applied_rev,omitempty"`
	DesiredRev   string       `json:"desired_rev,omitempty"`
	Drift        bool         `json:"drift"`
	ApplyErrors  []applyError `json:"apply_errors,omitempty"`
	LastReportAt string       `json:"last_report_at,omitempty"`
}

// PublishDevPatch broadcasts one dev's refreshed state as the contract-shaped
// `fleet-tile {dev_id, patch}` event — the one-event→one-signal→one-tile
// update path (VAL-FLEET-010). Unknown devs are a no-op.
func (s *Server) PublishDevPatch(ctx context.Context, devID string) {
	d, err := s.store.Dev(ctx, devID)
	if err != nil {
		return
	}
	dd := s.deriveDev(ctx, d)
	p := tilePatch{
		Status:       d.Status,
		AgentVer:     d.AgentVer,
		CLIVer:       d.CLIVer,
		TeamID:       d.TeamID,
		LastSeen:     d.LastSeen.UTC().Format(time.RFC3339),
		Consents:     &dd.Consents,
		Tokens30d:    dd.Tokens,
		ActiveRecs:   dd.ActiveRecs,
		AppliedRev:   dd.AppliedRev,
		DesiredRev:   dd.DesiredRev,
		Drift:        dd.Drift,
		ApplyErrors:  dd.ApplyErrors,
		LastReportAt: dd.LastReportAt,
	}
	if dd.Multiplier > 0 {
		p.Multiplier = &dd.Multiplier
	}
	s.PublishFleetEvent(ctx, EventFleetTile, map[string]any{"dev_id": devID, "patch": p})
}

// PublishFleetSummaryEvent recomputes the summary block and broadcasts it as a
// `fleet-summary` event so the hero/KPIs stay live without a refetch. The SPA
// renders the payload verbatim (VAL-FLEET-005/011).
func (s *Server) PublishFleetSummaryEvent(ctx context.Context) {
	devs, err := s.store.Devs(ctx)
	if err != nil {
		return
	}
	derived := make(map[string]devDerived, len(devs))
	for _, d := range devs {
		derived[d.DevID] = s.deriveDev(ctx, d)
	}
	s.PublishFleetEvent(ctx, EventFleetSummary, s.buildFleetSummary(ctx, devs, derived))
}
