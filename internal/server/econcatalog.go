package server

import (
	"net/http"
	"sort"

	"tokenomics/internal/core/econ"
	"tokenomics/internal/core/policy"
	"tokenomics/internal/store"
)

// Econ-catalog / provenance routes (mission-003, VAL-CAT-001 · VAL-LEDGER-001 ·
// VAL-NBA-001 · VAL-GAP-002). VAL-CAT-001 is the SINGLE provenance contract:
// every band ships its true mark (ProvAssumed | ProvVendorClaimed), NOTHING is
// stamped ProvMeasured (all 20 catalog seeds are estimates), and the ledger/NBA
// consume that contract rather than defining a second catalog truth.
// VAL-GAP-002 (pulse.vitals) is a FINDING, not a route — no vitals route exists
// here by design.
//
// Routes (registered in routes.go; all read-only):
//   GET /v1/econ/catalog  CapReadFleet  (real internal/core/econ catalog, marks intact)
//   GET /v1/econ/ledger   CapReadFleet  (provenance ledger; "what would make this
//        measured" per row — trust.ledger's honest form)
//   GET /v1/fleet/nba     CapReadFleet  (fleet-level next-best-action aggregated from
//        economics-consented per_rec_compliance; honest empty when none consents)
//
// THE ONE RULE THESE THREE HANDLERS EXIST TO ENFORCE: an estimate must never be
// able to pass for a measurement. Concretely, that forbids four defaults this code
// would otherwise take for free:
//
//  1. NO DEFAULTED MARK. A method's Provenance travels verbatim (provenanceMark);
//     an EMPTY mark reads "unmarked", never "assumed". Defaulting an unmarked band
//     to assumed would invent a grounding claim the catalog never made — and would
//     hide the one bug (a seed shipped without a mark) the mark exists to expose.
//  2. NO INVENTED LIFT. econ.MethodByID returns an IDENTITY method for an unknown
//     rec, so a user/authored rec would silently score "×1.0 — no lift". That is a
//     claim, not an absence. NBA uses econ.LookupMethod and OMITS the estimate.
//  3. NO FABRICATED SAMPLE. NBA aggregates only devices that granted the ECONOMICS
//     consent scope, and only their newest NON-SYNTHETIC report (store.Seed() runs
//     unconditionally, so every live server holds fixture rows — VAL-RCPT-008).
//     Zero consenting devices ⇒ an empty action list that SAYS the sample is empty;
//     "no data" and "nothing to do" are different answers and are reported as such.
//  4. NO DECORATIVE LEDGER. A ledger that only restates the catalog's own bands is
//     wallpaper. Each row names the CONCRETE missing input that would make it
//     measured, and the fleet-supply block says what the fleet can actually supply
//     today (whole-bar daily totals — never the per-section accounting the bands
//     are stated in).

// provUnmarked is the wire mark for a catalog seed that ships NO provenance. It is
// deliberately its own value: a band with no mark is a defect to surface, not an
// assumption to launder into ProvAssumed.
const provUnmarked = "unmarked"

// provenanceMark renders a method's provenance verbatim. Unknown/new marks pass
// through unchanged (forward tolerance); only the empty mark is named.
func provenanceMark(p econ.Provenance) string {
	if p == "" {
		return provUnmarked
	}
	return string(p)
}

// catalogMethod is the wire view of one econ.Method. It ADDS nothing to the model
// except the preview multiplier (which is itself derived from the bands below it,
// at the realistic claim over the default bar) — the bands and the mark are the
// core's, unaltered.
type catalogMethod struct {
	ID         string               `json:"id"`
	Label      string               `json:"label"`
	Plane      string               `json:"plane"`
	Provenance string               `json:"provenance"`
	BySection  map[string]econ.Band `json:"by_section"`
	Quality    *econ.Band           `json:"quality,omitempty"`
	// PreviewEffective is the realistic whole-bar effective-efficiency E=q/R over
	// econ.DefaultSections — the same bridge the TUI menu row uses. It inherits the
	// row's provenance: it is an ESTIMATE of an estimate, never a measurement.
	PreviewEffective float64 `json:"preview_effective"`
}

func (s *Server) handleEconCatalog(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}

	methods := econ.CatalogMethods()
	out := make([]catalogMethod, 0, len(methods))
	counts := map[string]int{}
	for _, m := range methods {
		mark := provenanceMark(m.Provenance)
		counts[mark]++
		out = append(out, catalogMethod{
			ID: m.ID, Label: m.Label, Plane: string(m.Plane), Provenance: mark,
			BySection: m.BySection, Quality: m.Quality,
			PreviewEffective: econ.PreviewEffective(m.ID),
		})
	}

	// measured_count is COUNTED, not asserted: hard-coding false here would make the
	// endpoint lie the day a seed is mis-marked. The catalog's own contract keeps it
	// at 0 (TestEconCatalog_NothingIsMeasured pins it); if it ever moves, the wire
	// says so.
	writeJSON(w, r, http.StatusOK, map[string]any{
		"sections":          econ.DefaultSections(),
		"methods":           out,
		"overlaps":          econ.OverlapPairs(),
		"provenance_counts": counts,
		"measured_count":    counts[string(econ.ProvMeasured)],
		"contract": "VAL-CAT-001: every band here is an ESTIMATE — 'assumed' is our own model, " +
			"'vendor-claimed' is a vendor's headline benchmark on the vendor's workload. None of it " +
			"was measured on this fleet. Overlapping methods (see overlaps) do not compound.",
	})
}

// ---- the provenance ledger ----------------------------------------------------

// ledgerRow is one catalog claim beside the concrete reason it is not yet a
// measurement. MeasuredBlockers is the load-bearing field: a row without it would
// just be the catalog again in a different font.
type ledgerRow struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Plane      string `json:"plane"`
	Provenance string `json:"provenance"`
	Measured   bool   `json:"measured"`
	// Claim* are the realistic-claim readouts of this row's own bands over the
	// default bar — what the row ASSERTS, so the blockers below have something to
	// be blockers of.
	ClaimMultiplier float64 `json:"claim_multiplier_realistic"`
	ClaimSavingsPct float64 `json:"claim_savings_pct_realistic"`
	ClaimEffective  float64 `json:"claim_effective_realistic"`
	// MeasuredBlockers is the missing INPUT list, in the caller's terms: what would
	// have to exist for this row's mark to become "measured".
	MeasuredBlockers []string `json:"measured_blockers"`
}

// measuredBlockers names what is concretely missing for one method, given what the
// fleet currently supplies. Every entry is an input someone could actually go and
// collect — a blocker list of platitudes would be as decorative as no list at all.
func measuredBlockers(m econ.Method, cov dailyCoverage) []string {
	var out []string

	// (a) The bands are stated PER SECTION of the context bar. Devices report a
	// whole-bar daily total (usage.daily_series) and nothing else — there is no
	// section-level token accounting anywhere in the report contract, so no band on
	// this row has anything to be checked against.
	out = append(out, "per-section token accounting for this workload: devices report whole-bar daily totals only (usage.daily_series), and this row's claim is stated per section of the context bar")

	// (b) Activation is not measurement. This is the single most seductive lie
	// available to this product: the install engine can prove a rec is ACTIVE, and
	// an active rec still has an ASSUMED band.
	out = append(out, "a paired before/after sample on the same workload with this method active, then inactive — activation proves presence, never savings")

	if m.Provenance == econ.ProvVendorClaimed {
		out = append(out, "replication on THIS fleet's section bar: the figure is a vendor benchmark run on the vendor's workload, not ours")
	}
	if m.Quality != nil {
		out = append(out, "an outcome signal for the quality band q≥1 (task success / rework rate): nothing in the report contract carries one, so useful-work-per-token has no measurable proxy")
	}
	if cov.DevsWithSeries == 0 {
		// Dynamic and honest: today, not even the whole-bar half of (a) is available.
		out = append(out, "at least one consented device reporting a usable daily series — right now zero do, so even a whole-bar before/after is not derivable")
	}
	return out
}

func (s *Server) handleEconLedger(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}

	// The fleet-supply block reuses the measured-usage coverage reader (measured.go):
	// consent-gated, synthetic-excluded, malformed-disclosed. The ledger carries no
	// money figure of its own, but it must not describe the fleet's evidence supply
	// using rows it would refuse to spend.
	_, cov, err := s.fleetDaily(r)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "fleet supply read failed")
		return
	}

	sections := econ.DefaultSections()
	methods := econ.CatalogMethods()
	rows := make([]ledgerRow, 0, len(methods))
	measuredRows := 0
	for _, m := range methods {
		ev := econ.Evaluate(sections, []econ.Method{m}, econ.ClaimRealistic)
		if m.Provenance == econ.ProvMeasured {
			measuredRows++ // counted, never asserted — see handleEconCatalog
		}
		rows = append(rows, ledgerRow{
			ID: m.ID, Label: m.Label, Plane: string(m.Plane),
			Provenance:      provenanceMark(m.Provenance),
			Measured:        m.Provenance == econ.ProvMeasured,
			ClaimMultiplier: ev.Multiplier,
			ClaimSavingsPct: ev.SavingsPct,
			ClaimEffective:  ev.EffectiveEfficiency,

			MeasuredBlockers: measuredBlockers(m, cov),
		})
	}

	writeJSON(w, r, http.StatusOK, map[string]any{
		"rows": rows,
		"fleet_supply": map[string]any{
			"coverage":                    cov,
			"per_section_accounting":      false,
			"synthetic_reports_excluded":  true,
			"whole_bar_daily_series_only": true,
			"note":                        "the fleet supplies whole-bar daily totals from usage-consented devices; the catalog's claims are per-section, so no row can be closed out with what is collected today",
		},
		"measured_rows": measuredRows,
		"contract": "VAL-LEDGER-001: this is the honest form of the trust ledger — every row states what it CLAIMS, " +
			"what its provenance actually is, and the concrete input still missing before it could be called measured. " +
			"No row in this catalog is measured.",
	})
}

// ---- fleet next-best-action ---------------------------------------------------

// nbaAction is one aggregated pending recommendation across the ECONOMICS-consented
// fleet. EstimatedEffective is a POINTER on purpose: a rec with no sectioned
// decomposition (a user/authored rec) has an UNKNOWN lift, and econ.MethodByID would
// hand back an identity method that scores it exactly ×1.0 — a fabricated "this
// changes nothing". Unknown is omitted; it is never zero-filled and never 1.0.
type nbaAction struct {
	RecID              string         `json:"rec_id"`
	Label              string         `json:"label"`
	Action             string         `json:"action"`
	ActionCounts       map[string]int `json:"action_counts"`
	DevicesPending     int            `json:"devices_pending"`
	DevicesSampled     int            `json:"devices_sampled"`
	EstimatedEffective *float64       `json:"estimated_effective_realistic,omitempty"`
	LiftProvenance     string         `json:"lift_provenance"`
	Score              *float64       `json:"score,omitempty"`
}

// nbaVerb says what a device would actually DO about a non-compliant outcome. One
// verb per outcome, derived from the reconcile brief — "act on this rec" without a
// verb is advice no one can execute.
func nbaVerb(o policy.RecOutcome) string {
	switch {
	case o.State == policy.StateForbidden:
		return "remove"
	case o.PendingRestart:
		return "restart"
	case !o.Detected:
		return "install"
	default:
		return "repair"
	}
}

// nbaAgg accumulates one rec across devices.
type nbaAgg struct {
	pending int
	verbs   map[string]int
}

func (s *Server) handleFleetNBA(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}

	devs, err := s.store.Devs(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "device list failed")
		return
	}

	consented, reporting, syntheticSkipped := 0, 0, 0
	byRec := map[string]*nbaAgg{}

	for _, d := range devs {
		// ECONOMICS scope, not usage: this aggregate is derived from a device's
		// economic posture. A device that never granted it contributes NOTHING — it is
		// not "compliant by default" and it is not a zero row.
		granted, err := s.store.HasConsent(r.Context(), d.DevID, store.ScopeEconomics)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "consent lookup failed")
			return
		}
		if !granted {
			continue
		}
		consented++

		reps, err := s.store.DevReports(r.Context(), d.DevID)
		if err != nil {
			continue
		}
		// Synthetic rows are fixture data that store.Seed() writes into every live
		// server. Aggregating them would recommend an action to a fleet on the strength
		// of devices that do not exist.
		rep, skipped, ok := latestUsableReport(reps)
		syntheticSkipped += skipped
		if !ok || rep.Reconcile == nil {
			continue
		}
		reporting++

		for _, o := range rep.Reconcile.PerRec {
			if o.Compliant {
				continue
			}
			a := byRec[o.ID]
			if a == nil {
				a = &nbaAgg{verbs: map[string]int{}}
				byRec[o.ID] = a
			}
			a.pending++
			a.verbs[nbaVerb(o)]++
		}
	}

	actions := make([]nbaAction, 0, len(byRec))
	for id, a := range byRec {
		act := nbaAction{
			RecID: id, Label: id, Action: dominantVerb(a.verbs), ActionCounts: a.verbs,
			DevicesPending: a.pending, DevicesSampled: reporting,
			LiftProvenance: "unknown",
		}
		if m, known := econ.LookupMethod(id); known {
			act.Label = m.Label
			act.LiftProvenance = provenanceMark(m.Provenance)
			eff := econ.PreviewEffective(id)
			act.EstimatedEffective = &eff
			// Score exists only where a lift estimate exists. An unknown-lift rec is
			// ranked by pending count alone rather than scored against a number nobody has.
			score := float64(a.pending) * (eff - 1)
			act.Score = &score
		}
		actions = append(actions, act)
	}

	// Deterministic order: score desc (scored rows first), then pending desc, then id.
	sort.Slice(actions, func(i, j int) bool {
		si, sj := actions[i].Score, actions[j].Score
		switch {
		case si != nil && sj != nil && *si != *sj:
			return *si > *sj
		case si != nil && sj == nil:
			return true
		case si == nil && sj != nil:
			return false
		}
		if actions[i].DevicesPending != actions[j].DevicesPending {
			return actions[i].DevicesPending > actions[j].DevicesPending
		}
		return actions[i].RecID < actions[j].RecID
	})

	out := map[string]any{
		"actions": actions,
		"sample": map[string]any{
			"devs_total":                 len(devs),
			"devs_economics_consented":   consented,
			"devs_reporting":             reporting,
			"reports_synthetic_excluded": syntheticSkipped,
		},
		"rank_basis": "devices_pending × (estimated realistic effective-efficiency − 1). The lift is an ESTIMATE from the econ catalog (see lift_provenance), never a measurement of this fleet; a rec with no sectioned decomposition carries no estimate and is ranked by pending count alone.",
	}

	// Three DIFFERENT empty answers. Collapsing them into one bare [] would let "we
	// are not allowed to look" masquerade as "there is nothing to do".
	switch {
	case consented == 0:
		out["empty_reason"] = "no device has granted the 'economics' consent scope — a fleet next-best-action is not derivable from this sample. That is not the same as 'no action needed'."
	case reporting == 0:
		out["empty_reason"] = "devices consent to economics but none has reported a usable (non-synthetic) reconcile brief yet — there is nothing to aggregate. That is not the same as 'no action needed'."
	case len(actions) == 0:
		out["empty_reason"] = "every economics-consented, reporting device is compliant with its assigned policy — this one IS 'no action needed'."
	}
	writeJSON(w, r, http.StatusOK, out)
}

// dominantVerb picks the display verb when devices disagree about what a rec needs
// (one must install it, another must restart it). The full breakdown always ships
// beside it in ActionCounts — the single verb is a convenience, the counts are the
// truth. Ties break alphabetically so the answer is deterministic.
func dominantVerb(verbs map[string]int) string {
	best, bestN := "", -1
	for v, n := range verbs {
		if n > bestN || (n == bestN && v < best) {
			best, bestN = v, n
		}
	}
	return best
}
