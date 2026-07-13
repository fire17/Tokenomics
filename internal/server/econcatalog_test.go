package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/core/econ"
	"tokenomics/internal/core/policy"
	"tokenomics/internal/store"
)

// The W-ECON honesty suite (VAL-CAT-001 · VAL-LEDGER-001 · VAL-NBA-001). Each test
// below pins ONE way these endpoints could present an estimate as a measurement —
// and every one of them is the DEFAULT behaviour of the obvious implementation:
// defaulting an unmarked band to "assumed", letting econ.MethodByID hand an unknown
// rec an identity ×1.0 lift, aggregating a device that never consented, laundering
// the always-seeded fixture reports into the sample, and collapsing "we may not
// look" into the same bare [] as "nothing to do".

// seedNBADev creates a device with (optionally) the economics consent scope and one
// report carrying the given reconcile brief. A nil brief means "reported, but no
// brief"; a nil-report device simply never reports.
func seedNBADev(t *testing.T, mem *store.Memory, devID string, econConsent, synthetic bool, brief *policy.ReconcileBrief) {
	t.Helper()
	ctx := context.Background()
	if _, err := mem.CreateDev(ctx, store.Dev{DevID: devID, TeamID: "eng", Status: "active"}); err != nil {
		t.Fatalf("create dev %s: %v", devID, err)
	}
	if econConsent {
		if err := mem.GrantConsent(ctx, devID, store.ScopeEconomics); err != nil {
			t.Fatalf("grant economics consent %s: %v", devID, err)
		}
	}
	rep := store.Report{
		DevID:       devID,
		Rev:         "rev1",
		GeneratedAt: time.Date(2026, 7, 12, 10, 0, 0, 0, time.UTC),
		Synthetic:   synthetic,
		Fields:      map[string]any{},
		Reconcile:   brief,
	}
	if _, err := mem.UpsertReport(ctx, rep); err != nil {
		t.Fatalf("upsert report %s: %v", devID, err)
	}
}

func briefWith(outcomes ...policy.RecOutcome) *policy.ReconcileBrief {
	return &policy.ReconcileBrief{PolicyRev: "r1", AppliedRev: "r1", PerRec: outcomes}
}

// pendingRec is a non-compliant, required, not-yet-installed rec — the common case.
func pendingRec(id string) policy.RecOutcome {
	return policy.RecOutcome{ID: id, State: policy.StateRequired, Known: true, Detected: false, Compliant: false}
}

func actionsOf(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["actions"].([]any)
	if !ok {
		t.Fatalf("actions is not a JSON array (a null here would be the silent-empty lie): %v", out["actions"])
	}
	rows := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		row, ok := r.(map[string]any)
		if !ok {
			t.Fatalf("action row is not an object: %v", r)
		}
		rows = append(rows, row)
	}
	return rows
}

// ---- VAL-CAT-001: nothing is measured, and no mark is invented ----------------

// TestProvenanceMark_EmptyMarkIsNotLaunderedToAssumed is the RED-PROOF of the whole
// lane: a seed that ships NO provenance must read "unmarked". Defaulting it to
// "assumed" would invent a grounding claim the catalog never made and would hide the
// very defect the mark exists to expose. (Red-proved by returning string(ProvAssumed)
// for the empty case — this test fails; restored — it passes.)
func TestProvenanceMark_EmptyMarkIsNotLaunderedToAssumed(t *testing.T) {
	if got := provenanceMark(""); got != provUnmarked {
		t.Fatalf("provenanceMark(\"\") = %q, want %q — an unmarked band was given a provenance it never claimed", got, provUnmarked)
	}
	if got := provenanceMark(econ.ProvVendorClaimed); got != "vendor-claimed" {
		t.Fatalf("provenanceMark(vendor-claimed) = %q — a vendor headline must not read as our own model figure", got)
	}
	if got := provenanceMark(econ.ProvAssumed); got != "assumed" {
		t.Fatalf("provenanceMark(assumed) = %q", got)
	}
}

// TestEconCatalog_NothingIsMeasuredAndMarksTravelIntact serves the REAL catalog and
// pins both halves of VAL-CAT-001: zero measured seeds, and every mark on the wire is
// the mark in internal/core/econ — not a default, not a rounding, not a rename.
func TestEconCatalog_NothingIsMeasuredAndMarksTravelIntact(t *testing.T) {
	_, _, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	out := measuredGet(t, ts, ts.URL, "/v1/econ/catalog")

	if got := out["measured_count"].(float64); got != 0 {
		t.Fatalf("measured_count = %v, want 0 — every catalog seed is an estimate (VAL-CAT-001)", got)
	}

	want := map[string]string{}
	for _, m := range econ.CatalogMethods() {
		want[m.ID] = string(m.Provenance)
	}
	methods, _ := out["methods"].([]any)
	if len(methods) != len(want) {
		t.Fatalf("served %d methods, catalog has %d — the server is not serving the real catalog", len(methods), len(want))
	}
	for _, raw := range methods {
		m := raw.(map[string]any)
		id := m["id"].(string)
		mark := m["provenance"].(string)
		if mark == string(econ.ProvMeasured) {
			t.Fatalf("method %s ships provenance=measured — no seed has ever been measured", id)
		}
		if mark != want[id] {
			t.Fatalf("method %s: provenance %q on the wire, %q in the catalog — the mark was rewritten in transit", id, mark, want[id])
		}
		if _, ok := m["by_section"]; !ok {
			t.Fatalf("method %s: bands missing — a mark without its bands is not the contract", id)
		}
	}

	// Bands travel by value: spot-check a vendor-claimed-shaped row's realistic band
	// against the core, so a silent re-derivation would be caught.
	src, ok := econ.LookupMethod("codex-utilization")
	if !ok {
		t.Fatal("codex-utilization vanished from the core catalog")
	}
	for _, raw := range methods {
		m := raw.(map[string]any)
		if m["id"] != "codex-utilization" {
			continue
		}
		sec := m["by_section"].(map[string]any)[econ.SectionReasoning].(map[string]any)
		if got := sec["realistic"].(float64); got != src.BySection[econ.SectionReasoning].Realistic {
			t.Fatalf("codex-utilization reasoning realistic band = %v on the wire, %v in core", got, src.BySection[econ.SectionReasoning].Realistic)
		}
		if _, ok := m["quality"]; !ok {
			t.Fatal("codex-utilization lost its quality band on the wire — q≥1 is part of its claim")
		}
	}
}

// ---- VAL-LEDGER-001: a ledger that only restates the catalog is decoration ------

func TestEconLedger_EveryRowNamesWhatWouldMakeItMeasured(t *testing.T) {
	_, _, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	out := measuredGet(t, ts, ts.URL, "/v1/econ/ledger")

	if got := out["measured_rows"].(float64); got != 0 {
		t.Fatalf("measured_rows = %v, want 0", got)
	}
	rows, _ := out["rows"].([]any)
	if len(rows) != len(econ.CatalogMethods()) {
		t.Fatalf("ledger has %d rows, catalog has %d", len(rows), len(econ.CatalogMethods()))
	}

	sawVendorReplication, sawQualitySignal := false, false
	for _, raw := range rows {
		row := raw.(map[string]any)
		id := row["id"].(string)
		if row["measured"].(bool) {
			t.Fatalf("row %s claims measured=true", id)
		}
		blockers, _ := row["measured_blockers"].([]any)
		if len(blockers) < 2 {
			t.Fatalf("row %s carries %d blockers — a row that cannot say what it is MISSING is just the catalog in a different font", id, len(blockers))
		}
		// The claim must be present too: blockers with nothing to block are noise.
		if _, ok := row["claim_multiplier_realistic"]; !ok {
			t.Fatalf("row %s states no claim", id)
		}
		for _, b := range blockers {
			s := b.(string)
			if row["provenance"] == string(econ.ProvVendorClaimed) && strings.Contains(s, "vendor benchmark") {
				sawVendorReplication = true
			}
			if strings.Contains(s, "quality band") {
				sawQualitySignal = true
			}
		}
	}
	if !sawVendorReplication {
		t.Fatal("no vendor-claimed row demanded replication on OUR bar — a vendor's benchmark on a vendor's workload is not our measurement")
	}
	if !sawQualitySignal {
		t.Fatal("no quality-band row named the missing outcome signal — q≥1 with no proxy is the least measurable claim in the model")
	}
}

// TestEconLedger_FleetSupplyExcludesSyntheticAndMalformed: the ledger describes what
// evidence the fleet ACTUALLY supplies. store.Seed() writes fixture reports into every
// live server; a supply block that counted them would overstate the fleet's ability to
// close a row out.
func TestEconLedger_FleetSupplyExcludesSyntheticAndMalformed(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedMeasuredDev(t, mem, "dev-real", true, false, realSeries())
	seedMeasuredDev(t, mem, "dev-fixture", true, true, realSeries())     // synthetic taint
	seedMeasuredDev(t, mem, "dev-bad", true, false, []int{1, 2, 3})      // the fixture's wrong shape
	seedMeasuredDev(t, mem, "dev-noconsent", false, false, realSeries()) // no usage consent
	out := measuredGet(t, ts, ts.URL, "/v1/econ/ledger")

	supply := out["fleet_supply"].(map[string]any)
	if supply["per_section_accounting"].(bool) {
		t.Fatal("fleet_supply claims per-section accounting exists — it does not, and the catalog's bands are stated per section")
	}
	cov := supply["coverage"].(map[string]any)
	if got := cov["devs_with_series"].(float64); got != 1 {
		t.Fatalf("devs_with_series = %v, want 1 (only dev-real supplies usable data)", got)
	}
	if got := cov["reports_synthetic_excluded"].(float64); got != 1 {
		t.Fatalf("reports_synthetic_excluded = %v, want 1 — a fixture row was counted as fleet evidence", got)
	}
	if got := cov["devs_malformed"].(float64); got != 1 {
		t.Fatalf("devs_malformed = %v, want 1 — the malformed series must be dropped whole AND disclosed", got)
	}
}

// ---- VAL-NBA-001: consent, taint, and three different kinds of empty -----------

func TestFleetNBA_EmptyFleetSaysTheSampleIsEmpty(t *testing.T) {
	_, _, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	out := measuredGet(t, ts, ts.URL, "/v1/fleet/nba")

	if rows := actionsOf(t, out); len(rows) != 0 {
		t.Fatalf("actions = %v on an empty fleet — a recommendation was fabricated from nothing", rows)
	}
	reason, ok := out["empty_reason"].(string)
	if !ok || !strings.Contains(reason, "economics") {
		t.Fatalf("empty_reason = %q — an empty [] with no reason lets 'we may not look' pass for 'nothing to do'", reason)
	}
}

// TestFleetNBA_UnconsentedDeviceIsNotAggregated: the device is drowning in pending
// recs. Without the economics scope it contributes NOTHING — not a zero row, not a
// "compliant" row.
func TestFleetNBA_UnconsentedDeviceIsNotAggregated(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedNBADev(t, mem, "dev-noconsent", false, false, briefWith(
		pendingRec("plan-arbitrage"), pendingRec("auto-compaction"), pendingRec("nexus"),
	))
	out := measuredGet(t, ts, ts.URL, "/v1/fleet/nba")

	if rows := actionsOf(t, out); len(rows) != 0 {
		t.Fatalf("aggregated %d action(s) from a device that never granted the economics scope: %v", len(rows), rows)
	}
	sample := out["sample"].(map[string]any)
	if got := sample["devs_economics_consented"].(float64); got != 0 {
		t.Fatalf("devs_economics_consented = %v, want 0", got)
	}
	if got := sample["devs_total"].(float64); got != 1 {
		t.Fatalf("devs_total = %v, want 1 — the device exists, we are simply not allowed to derive from it", got)
	}
}

// TestFleetNBA_SyntheticReportIsNotAggregated: store.Seed() runs unconditionally, so a
// live server always holds fixture rows. Recommending a fleet action on their strength
// is advice derived from devices that do not exist (VAL-RCPT-008).
func TestFleetNBA_SyntheticReportIsNotAggregated(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedNBADev(t, mem, "dev-fixture", true, true, briefWith(pendingRec("plan-arbitrage")))
	out := measuredGet(t, ts, ts.URL, "/v1/fleet/nba")

	if rows := actionsOf(t, out); len(rows) != 0 {
		t.Fatalf("aggregated %d action(s) out of a SYNTHETIC report: %v", len(rows), rows)
	}
	sample := out["sample"].(map[string]any)
	if got := sample["reports_synthetic_excluded"].(float64); got != 1 {
		t.Fatalf("reports_synthetic_excluded = %v, want 1 — the exclusion must be disclosed, not silent", got)
	}
	if got := sample["devs_reporting"].(float64); got != 0 {
		t.Fatalf("devs_reporting = %v, want 0 — a device whose only report is a fixture has not reported", got)
	}
	if reason, _ := out["empty_reason"].(string); !strings.Contains(reason, "usable") {
		t.Fatalf("empty_reason = %q, want the 'consented but nothing usable reported' answer", reason)
	}
}

// TestFleetNBA_UnknownRecGetsNoInventedLift is the second red-proof: econ.MethodByID
// returns an IDENTITY method for an unknown rec, which would score a user/authored rec
// exactly ×1.0 — "installing this changes nothing" is a CLAIM, and nobody measured it.
// Unknown lift is omitted, never zero-filled.
func TestFleetNBA_UnknownRecGetsNoInventedLift(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedNBADev(t, mem, "dev-a", true, false, briefWith(
		pendingRec("plan-arbitrage"),    // a real catalog method
		pendingRec("acme-internal-rec"), // authored elsewhere; no sectioned decomposition exists
	))
	out := measuredGet(t, ts, ts.URL, "/v1/fleet/nba")

	rows := actionsOf(t, out)
	if len(rows) != 2 {
		t.Fatalf("want 2 pending recs, got %d: %v", len(rows), rows)
	}
	byID := map[string]map[string]any{}
	for _, r := range rows {
		byID[r["rec_id"].(string)] = r
	}

	known := byID["plan-arbitrage"]
	if known["lift_provenance"] != string(econ.ProvAssumed) {
		t.Fatalf("plan-arbitrage lift_provenance = %v, want assumed — the ESTIMATE must be labelled as one", known["lift_provenance"])
	}
	if _, ok := known["estimated_effective_realistic"]; !ok {
		t.Fatal("plan-arbitrage carries no lift estimate though the catalog has one")
	}

	unknown := byID["acme-internal-rec"]
	if v, present := unknown["estimated_effective_realistic"]; present {
		t.Fatalf("acme-internal-rec was given a lift of %v — it has NO sectioned decomposition, so its lift is unknown, not ×1.0", v)
	}
	if _, present := unknown["score"]; present {
		t.Fatal("acme-internal-rec was scored against a lift nobody has")
	}
	if unknown["lift_provenance"] != "unknown" {
		t.Fatalf("acme-internal-rec lift_provenance = %v, want \"unknown\"", unknown["lift_provenance"])
	}
	if unknown["devices_pending"].(float64) != 1 {
		t.Fatal("an unknown-lift rec must still be REPORTED — it is unrankable, not invisible")
	}
}

// TestFleetNBA_CompliantFleetIsNotTheSameEmptyAsNoData: three empties, three answers.
func TestFleetNBA_CompliantFleetIsNotTheSameEmptyAsNoData(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedNBADev(t, mem, "dev-good", true, false, briefWith(
		policy.RecOutcome{ID: "plan-arbitrage", State: policy.StateRequired, Known: true, Detected: true, Compliant: true},
	))
	out := measuredGet(t, ts, ts.URL, "/v1/fleet/nba")

	if rows := actionsOf(t, out); len(rows) != 0 {
		t.Fatalf("a compliant fleet produced actions: %v", rows)
	}
	reason, _ := out["empty_reason"].(string)
	if !strings.Contains(reason, "no action needed") {
		t.Fatalf("empty_reason = %q — a converged fleet is the ONE empty that really means 'nothing to do', and it must not read like the others", reason)
	}
	if got := out["sample"].(map[string]any)["devs_reporting"].(float64); got != 1 {
		t.Fatalf("devs_reporting = %v, want 1", got)
	}
}

// TestFleetNBA_VerbAndRankAreDerivedNotAsserted: the action verb comes from the
// reconcile outcome (install vs restart vs remove), and devices that disagree ship the
// full breakdown rather than a single tidy verb that hides half the fleet.
func TestFleetNBA_VerbAndRankAreDerivedNotAsserted(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedNBADev(t, mem, "dev-a", true, false, briefWith(
		policy.RecOutcome{ID: "nexus", State: policy.StateRequired, Known: true, Detected: false},
		policy.RecOutcome{ID: "caveman", State: policy.StateForbidden, Known: true, Detected: true},
	))
	seedNBADev(t, mem, "dev-b", true, false, briefWith(
		policy.RecOutcome{ID: "nexus", State: policy.StateRequired, Known: true, Detected: true, PendingRestart: true},
	))
	out := measuredGet(t, ts, ts.URL, "/v1/fleet/nba")

	byID := map[string]map[string]any{}
	for _, r := range actionsOf(t, out) {
		byID[r["rec_id"].(string)] = r
	}
	if got := byID["caveman"]["action"]; got != "remove" {
		t.Fatalf("forbidden+detected rec action = %v, want remove", got)
	}
	nexus := byID["nexus"]
	if got := nexus["devices_pending"].(float64); got != 2 {
		t.Fatalf("nexus devices_pending = %v, want 2", got)
	}
	counts := nexus["action_counts"].(map[string]any)
	if counts["install"].(float64) != 1 || counts["restart"].(float64) != 1 {
		t.Fatalf("action_counts = %v — devices needing DIFFERENT things must not be flattened into one verb", counts)
	}
	if _, ok := out["rank_basis"].(string); !ok {
		t.Fatal("no rank_basis — an ordering derived from estimates must say so")
	}
}
