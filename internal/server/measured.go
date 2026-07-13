package server

import (
	"net/http"
	"sort"
	"strconv"

	"tokenomics/internal/core/policy"
	"tokenomics/internal/store"
)

// Measured-usage routes (mission-003, VAL-DAILY-001/002 · VAL-GAP-001 ·
// VAL-COMPLY-001 · VAL-ENROLL-001). Owner lane W-MEASURED died on the account's
// weekly agent limit before it ran; main implemented these against W-FOUND's
// contract (the header it left is preserved below, and honored line by line).
//
// All per-day figures come from the shared devDailySeries reader (dailyseries.go)
// — strict shape validation, malformed (fixture) series excluded with an honest
// coverage note, zero-filled days MARKED (never rendered as measured $0),
// consent-gated (a non-consenting device contributes nothing). $/session is NOT
// served (sessions are not reported; the SPA's ASSUMED_SESSIONS_PER_DAY=9 divisor
// is a fabrication — FORK-5-B): omit it, never zero-fill it.
//
// SYNTHETIC ROWS ARE EXCLUDED FROM EVERY MONEY FIGURE (VAL-RCPT-008). store.Seed()
// runs unconditionally, so a live server always holds fixture reports; they carry
// the persisted taint marker, and a spend number that quietly includes them is a
// fabricated spend number. Excluded rows are COUNTED and disclosed in coverage —
// dropping them silently would make a thin sample look like a full one.
//
// Routes (registered in routes.go; all read-only):
//   GET /v1/fleet/usage/daily     CapReadFleet  (org per-day series — spend.perday)
//   GET /v1/devs/{id}/usage/daily CapReadFleet  (device trend — fleet.trend)
//   GET /v1/fleet/usage/unit      CapReadFleet  ($/1M + $/active-day; NO $/session)
//   GET /v1/fleet/compliance      CapReadFleet  (from rep.Reconcile — the REAL
//        source; Report.Compliance has no production writer, VAL-COMPLY-001)
//   GET /v1/enroll/funnel         CapReadFleet  (minted/enrolled/reporting/converged;
//        a stage the server cannot compute is OMITTED, never zero-filled)

// dailyCoverage is the honesty ledger every measured response carries: what the
// number is made of, and what it is missing. A caller that cannot see the sample
// cannot judge the figure.
type dailyCoverage struct {
	DevsTotal      int `json:"devs_total"`
	DevsConsented  int `json:"devs_consented"`
	DevsWithSeries int `json:"devs_with_series"`
	// DevsMalformed carries a daily-series field that does not conform. Their data is
	// dropped whole — never coerced — and this count says so out loud.
	DevsMalformed int `json:"devs_malformed"`
	// ReportsSynthetic were excluded from money figures (fixture/dev-seam taint).
	ReportsSynthetic int `json:"reports_synthetic_excluded"`
}

// dayPoint is one calendar day of the org series. ZeroFilled marks a day the engine
// padded to keep the 14-day window stable: it is a real member of the series but NOT
// a measured trough, and a chart that renders it as $0 spend is telling a lie the
// data never told.
type dayPoint struct {
	Date       string  `json:"date"`
	Tokens     int64   `json:"tokens"`
	CostUSD    float64 `json:"cost_usd"`
	Devs       int     `json:"devs"`
	ZeroFilled bool    `json:"zero_filled,omitempty"`
}

// latestUsableReport returns a device's newest NON-SYNTHETIC report, and how many
// synthetic rows it skipped. DevReports is ascending by GeneratedAt.
func latestUsableReport(reps []store.Report) (store.Report, int, bool) {
	skipped := 0
	for i := len(reps) - 1; i >= 0; i-- {
		if reps[i].Synthetic {
			skipped++
			continue
		}
		return reps[i], skipped, true
	}
	return store.Report{}, skipped, false
}

// fleetDaily aggregates the consented, non-synthetic per-day series across the fleet.
func (s *Server) fleetDaily(r *http.Request) ([]dayPoint, dailyCoverage, error) {
	var cov dailyCoverage
	devs, err := s.store.Devs(r.Context())
	if err != nil {
		return nil, cov, err
	}
	cov.DevsTotal = len(devs)

	type agg struct {
		tokens  int64
		cost    float64
		devs    int
		allZero bool
	}
	byDate := map[string]*agg{}

	for _, d := range devs {
		granted, err := s.store.HasConsent(r.Context(), d.DevID, store.ScopeUsage)
		if err != nil {
			return nil, cov, err
		}
		if !granted {
			continue // no usage consent → contributes nothing (derivation, not collection)
		}
		cov.DevsConsented++

		reps, err := s.store.DevReports(r.Context(), d.DevID)
		if err != nil {
			continue
		}
		rep, skipped, ok := latestUsableReport(reps)
		cov.ReportsSynthetic += skipped
		if !ok {
			continue
		}
		series, status := devDailySeries(rep)
		switch status {
		case dailySeriesMalformed:
			cov.DevsMalformed++ // dropped whole, disclosed — never coerced
			continue
		case dailySeriesAbsent:
			continue
		}
		cov.DevsWithSeries++
		for _, p := range series {
			a := byDate[p.Date]
			if a == nil {
				a = &agg{allZero: true}
				byDate[p.Date] = a
			}
			a.tokens += p.Tokens
			a.cost += p.CostUSD
			a.devs++
			if p.Tokens != 0 || p.CostUSD != 0 {
				a.allZero = false
			}
		}
	}

	out := make([]dayPoint, 0, len(byDate))
	for date, a := range byDate {
		out = append(out, dayPoint{
			Date: date, Tokens: a.tokens, CostUSD: a.cost, Devs: a.devs,
			// A day is only a padded zero if EVERY contributing device padded it. One
			// device's real zero beside another's spend is a measured low day.
			ZeroFilled: a.allZero,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out, cov, nil
}

func (s *Server) handleFleetUsageDaily(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	days, cov, err := s.fleetDaily(r)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "usage read failed")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"days": days, "coverage": cov})
}

func (s *Server) handleDevUsageDaily(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	devID := r.PathValue("id")

	granted, err := s.store.HasConsent(r.Context(), devID, store.ScopeUsage)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "consent lookup failed")
		return
	}
	if !granted {
		// Not an error and not an empty series: the device HAS a trend, we are simply
		// not allowed to derive it. Saying so beats rendering a flat line.
		writeJSON(w, r, http.StatusOK, map[string]any{
			"dev_id": devID, "days": []dayPoint{}, "consented": false,
			"note": "no usage consent for this device — its trend is not derivable, not empty",
		})
		return
	}

	reps, err := s.store.DevReports(r.Context(), devID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "report read failed")
		return
	}
	rep, skipped, ok := latestUsableReport(reps)
	if !ok {
		writeJSON(w, r, http.StatusOK, map[string]any{
			"dev_id": devID, "days": []dayPoint{}, "consented": true,
			"reports_synthetic_excluded": skipped,
		})
		return
	}
	series, status := devDailySeries(rep)
	if status == dailySeriesMalformed {
		writeJSON(w, r, http.StatusOK, map[string]any{
			"dev_id": devID, "days": []dayPoint{}, "consented": true,
			"reports_synthetic_excluded": skipped,
			"note":                       "this device's reported daily series does not conform and was dropped whole — it is not being coerced into a chart",
		})
		return
	}

	days := make([]dayPoint, 0, len(series))
	for _, p := range series {
		days = append(days, dayPoint{
			Date: p.Date, Tokens: p.Tokens, CostUSD: p.CostUSD, Devs: 1,
			ZeroFilled: p.Tokens == 0 && p.CostUSD == 0,
		})
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"dev_id": devID, "days": days, "consented": true,
		"reports_synthetic_excluded": skipped,
	})
}

func (s *Server) handleFleetUsageUnit(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	days, cov, err := s.fleetDaily(r)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "usage read failed")
		return
	}

	var tokens int64
	var cost float64
	activeDays := 0
	for _, d := range days {
		tokens += d.Tokens
		cost += d.CostUSD
		if !d.ZeroFilled && d.Tokens > 0 {
			activeDays++ // a padded day is not a day someone worked
		}
	}

	out := map[string]any{"coverage": cov, "active_days": activeDays}
	// Every unit figure is OMITTED when its denominator is zero. A dividend over no
	// data is not "0.00" — it is unknown, and printing 0.00 invites a decision.
	if tokens > 0 {
		out["cost_per_1m_tokens"] = cost / (float64(tokens) / 1_000_000)
	}
	if activeDays > 0 {
		out["cost_per_active_day"] = cost / float64(activeDays)
	}
	// $/session is deliberately absent (FORK-5-B): sessions are not reported, and the
	// SPA's fixed sessions-per-day divisor invented one. An omitted field is honest;
	// a fabricated one is not.
	out["session_cost_note"] = "not served: sessions are not reported, so $/session cannot be measured — any figure would be an assumed divisor"
	writeJSON(w, r, http.StatusOK, out)
}

func (s *Server) handleFleetCompliance(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	devs, err := s.store.Devs(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "device list failed")
		return
	}

	type row struct {
		DevID  string `json:"dev_id"`
		Status string `json:"status"`
		Detail string `json:"detail,omitempty"`
	}
	rows := make([]row, 0, len(devs))
	unreported := 0

	for _, d := range devs {
		reps, err := s.store.DevReports(r.Context(), d.DevID)
		if err != nil {
			continue
		}
		rep, _, ok := latestUsableReport(reps)
		if !ok || rep.Reconcile == nil {
			// A device that never reported is NOT compliant and NOT non-compliant. It is
			// unknown, and reporting it as either is the fabrication VAL-COMPLY-001 exists
			// to prevent (Report.Compliance has no production writer; rep.Reconcile is the
			// only real source).
			unreported++
			rows = append(rows, row{DevID: d.DevID, Status: "unknown", Detail: "no reconcile brief reported yet"})
			continue
		}
		rec := rep.Reconcile
		switch {
		case len(rec.Violations) > 0:
			rows = append(rows, row{
				DevID: d.DevID, Status: "noncompliant",
				Detail: violationSummary(rec.Violations),
			})
		case !rec.Converged:
			rows = append(rows, row{
				DevID: d.DevID, Status: "drift",
				Detail: driftSummary(rec.PerRec),
			})
		default:
			rows = append(rows, row{DevID: d.DevID, Status: "compliant"})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].DevID < rows[j].DevID })
	writeJSON(w, r, http.StatusOK, map[string]any{
		"devices":            rows,
		"devs_total":         len(devs),
		"devs_unreported":    unreported,
		"source_of_truth":    "report.reconcile",
		"synthetic_excluded": true,
	})
}

func (s *Server) handleEnrollFunnel(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	devs, err := s.store.Devs(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "device list failed")
		return
	}

	enrolled, reporting, converged := 0, 0, 0
	for _, d := range devs {
		enrolled++
		reps, err := s.store.DevReports(r.Context(), d.DevID)
		if err != nil {
			continue
		}
		rep, _, ok := latestUsableReport(reps)
		if !ok {
			continue
		}
		reporting++
		if rep.Reconcile != nil && rep.Reconcile.Converged {
			converged++
		}
	}

	stages := []map[string]any{
		{"stage": "enrolled", "count": enrolled},
		{"stage": "reporting", "count": reporting},
		{"stage": "converged", "count": converged},
	}
	out := map[string]any{"stages": stages}

	// MINTED is only served when it is measurable. Enrollment tokens are stored by hash
	// and consumed on use, so outstanding tokens are NOT the count ever minted — a
	// funnel that showed outstanding-as-minted would shrink every time someone enrolled.
	// An omitted stage is honest; a wrong one silently reframes the whole funnel.
	if toks, err := s.store.EnrollTokens(r.Context()); err == nil {
		out["tokens_outstanding"] = len(toks)
	}
	out["minted_note"] = "omitted: enrollment tokens are single-use and stored by hash, so the number ever MINTED is not recoverable — only those still outstanding are"
	writeJSON(w, r, http.StatusOK, out)
}

// violationSummary names the violation KINDS only. policy.Violation.Detail is
// documented secret-free, but it is free text authored on the device — a fleet
// view that echoes it verbatim widens the blast radius of any device that gets it
// wrong. The kind is enough to act on; the detail stays on the per-device view.
func violationSummary(vs []policy.Violation) string {
	if len(vs) == 0 {
		return ""
	}
	first := vs[0].Kind
	if first == "" {
		first = "policy violation"
	}
	if len(vs) == 1 {
		return first
	}
	return first + " (+" + strconv.Itoa(len(vs)-1) + " more)"
}

// driftSummary names the recs that have not converged, so "drift" is actionable
// rather than a mood.
func driftSummary(recs []policy.RecOutcome) string {
	var pending []string
	for _, rc := range recs {
		if !rc.Compliant {
			pending = append(pending, rc.ID)
		}
	}
	if len(pending) == 0 {
		return "not converged"
	}
	sort.Strings(pending)
	if len(pending) == 1 {
		return "pending: " + pending[0]
	}
	return "pending: " + pending[0] + " (+" + strconv.Itoa(len(pending)-1) + " more)"
}
