package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/snapshot"
	"tokenomics/internal/store"
)

// The W-MEASURED honesty suite. Every test below pins ONE way these endpoints could
// quietly fabricate a number, because each is a mistake the code would otherwise make
// by default: coercing a malformed series, laundering fixture rows into spend,
// deriving usage without consent, rendering a padded day as a measured $0, dividing
// by an assumed session count, and calling a silent device "compliant".

// seedMeasuredDev creates a consented device (consent granted unless withConsent is
// false) carrying one report with the given daily series and synthetic taint.
func seedMeasuredDev(t *testing.T, mem *store.Memory, devID string, withConsent bool, synthetic bool, series any) {
	t.Helper()
	ctx := context.Background()
	if _, err := mem.CreateDev(ctx, store.Dev{DevID: devID, TeamID: "eng", Status: "active"}); err != nil {
		t.Fatalf("create dev %s: %v", devID, err)
	}
	if withConsent {
		if err := mem.GrantConsent(ctx, devID, store.ScopeUsage); err != nil {
			t.Fatalf("grant consent %s: %v", devID, err)
		}
	}
	rep := store.Report{
		DevID:       devID,
		Rev:         "rev1",
		GeneratedAt: time.Date(2026, 7, 12, 10, 0, 0, 0, time.UTC),
		Synthetic:   synthetic,
		Fields:      map[string]any{},
	}
	if series != nil {
		rep.Fields[dailySeriesKey] = series
	}
	if _, err := mem.UpsertReport(ctx, rep); err != nil {
		t.Fatalf("upsert report %s: %v", devID, err)
	}
}

func realSeries() []snapshot.DailyPoint {
	return []snapshot.DailyPoint{
		{Date: "2026-07-10", Tokens: 1_000_000, CostUSD: 3.0},
		{Date: "2026-07-11", Tokens: 0, CostUSD: 0}, // the engine's zero-fill pad
		{Date: "2026-07-12", Tokens: 1_000_000, CostUSD: 3.0},
	}
}

func measuredGet(t *testing.T, ts interface{ Client() *http.Client }, url, path string) map[string]any {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url+path, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("X-Dev-Role", "Admin")
	req.Header.Set("X-Dev-Sub", "alice")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200", path, resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return out
}

func coverageOf(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	cov, ok := out["coverage"].(map[string]any)
	if !ok {
		t.Fatalf("response carries no coverage block: %v", out)
	}
	return cov
}

// TestFleetUsageDaily_MalformedSeriesIsDroppedAndDisclosed is the reason the strict
// reader exists. store.Seed()'s fixture writes []int{1,2,3} under the daily-series
// key, so a live server ALWAYS holds a malformed series. A reader that coerced it
// (read positionally, truncate, best-effort) would invent three days of usage out of
// a fixture. It must contribute nothing — and the response must SAY it dropped a
// device, because a silently thin sample reads as a full one.
func TestFleetUsageDaily_MalformedSeriesIsDroppedAndDisclosed(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedMeasuredDev(t, mem, "d-bad", true, false, []int{1, 2, 3}) // the fixture's shape

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/usage/daily")
	days, _ := out["days"].([]any)
	if len(days) != 0 {
		t.Fatalf("a malformed series produced %d days of usage — it was coerced, not rejected: %v", len(days), days)
	}
	cov := coverageOf(t, out)
	if cov["devs_malformed"] != float64(1) {
		t.Errorf("devs_malformed = %v, want 1 (the drop must be disclosed, not silent)", cov["devs_malformed"])
	}
	if cov["devs_with_series"] != float64(0) {
		t.Errorf("devs_with_series = %v, want 0", cov["devs_with_series"])
	}
}

// TestFleetUsageDaily_SyntheticReportIsExcludedFromSpend pins VAL-RCPT-008 at the
// money surface: a fixture/dev-seam report carries a PERFECTLY WELL-FORMED series.
// Nothing about its shape betrays it — only the persisted taint marker does. Spend
// derived from it is fabricated spend.
func TestFleetUsageDaily_SyntheticReportIsExcludedFromSpend(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedMeasuredDev(t, mem, "d-synth", true, true, realSeries()) // taint = true

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/usage/daily")
	days, _ := out["days"].([]any)
	if len(days) != 0 {
		t.Fatalf("a SYNTHETIC report's series was served as measured spend: %v", days)
	}
	cov := coverageOf(t, out)
	if cov["reports_synthetic_excluded"] != float64(1) {
		t.Errorf("reports_synthetic_excluded = %v, want 1 (excluded rows are counted, not dropped silently)",
			cov["reports_synthetic_excluded"])
	}
}

// TestFleetUsageDaily_UnconsentedDeviceContributesNothing: usage consent gates
// DERIVATION, not just collection. A device that never granted usage scope has its
// series ignored even though the row sits right there in the store.
func TestFleetUsageDaily_UnconsentedDeviceContributesNothing(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedMeasuredDev(t, mem, "d-noconsent", false, false, realSeries())

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/usage/daily")
	if days, _ := out["days"].([]any); len(days) != 0 {
		t.Fatalf("an unconsented device's usage was aggregated anyway: %v", days)
	}
	cov := coverageOf(t, out)
	if cov["devs_total"] != float64(1) || cov["devs_consented"] != float64(0) {
		t.Errorf("coverage = %v, want 1 total / 0 consented (the gap must be visible)", cov)
	}
}

// TestFleetUsageDaily_ZeroFilledDayIsMarkedNotMeasured: the engine pads the 14-day
// window so the chart's x-axis stays stable. A padded day is a real series member and
// a fake trough — rendering it as a measured $0 invites "what happened Saturday?"
// about a day nobody measured.
func TestFleetUsageDaily_ZeroFilledDayIsMarkedNotMeasured(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedMeasuredDev(t, mem, "d-ok", true, false, realSeries())

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/usage/daily")
	days, _ := out["days"].([]any)
	if len(days) != 3 {
		t.Fatalf("days = %d, want 3", len(days))
	}
	byDate := map[string]map[string]any{}
	for _, d := range days {
		m := d.(map[string]any)
		byDate[m["date"].(string)] = m
	}
	if pad := byDate["2026-07-11"]; pad["zero_filled"] != true {
		t.Errorf("the padded day is not marked zero_filled: %v", pad)
	}
	if spend := byDate["2026-07-12"]; spend["zero_filled"] == true {
		t.Errorf("a measured spend day was marked zero_filled: %v", spend)
	}
}

// TestFleetUsageUnit_NeverServesCostPerSession is FORK-5-B, red-proofed: the SPA
// divided spend by a hardcoded ASSUMED_SESSIONS_PER_DAY=9 and printed the result as
// $/session. Sessions are NOT reported by any device, so no such figure is derivable
// at any layer. The server must not serve one under any key — an omitted field is
// honest, a fabricated one is a number someone will budget against.
func TestFleetUsageUnit_NeverServesCostPerSession(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedMeasuredDev(t, mem, "d-ok", true, false, realSeries())

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/usage/unit")
	for k := range out {
		if k == "cost_per_session" || k == "session_cost" || k == "cost_per_session_usd" {
			t.Fatalf("the server served a $/session figure (%q) — sessions are not measured anywhere: %v", k, out)
		}
	}
	// The derivable units ARE served: 2M tokens / $6.00 over 2 active days (the padded
	// day is not a day anyone worked).
	if got := out["cost_per_1m_tokens"]; got != float64(3) {
		t.Errorf("cost_per_1m_tokens = %v, want 3", got)
	}
	if got := out["active_days"]; got != float64(2) {
		t.Errorf("active_days = %v, want 2 (a zero-filled pad is not an active day)", got)
	}
	if got := out["cost_per_active_day"]; got != float64(3) {
		t.Errorf("cost_per_active_day = %v, want 3 ($6 over 2 real days)", got)
	}
}

// TestFleetUsageUnit_OmitsUnitsWhenTheDenominatorIsZero: with no usable data the
// answer is UNKNOWN, not $0.00. A zero unit-cost printed on an empty fleet reads as
// "we spend nothing" and is the cheapest possible lie to tell.
func TestFleetUsageUnit_OmitsUnitsWhenTheDenominatorIsZero(t *testing.T) {
	_, _, ts, _ := ringDeployHarness(t, ringDeployBase(t))

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/usage/unit")
	if _, present := out["cost_per_1m_tokens"]; present {
		t.Errorf("cost_per_1m_tokens was served with zero tokens measured: %v", out)
	}
	if _, present := out["cost_per_active_day"]; present {
		t.Errorf("cost_per_active_day was served with zero active days: %v", out)
	}
}

// TestFleetCompliance_SilentDeviceIsUnknownNotCompliant is VAL-COMPLY-001. The
// tempting default — no violations reported means compliant — turns every device that
// has never phoned home into a green row. Unknown is its own state.
func TestFleetCompliance_SilentDeviceIsUnknownNotCompliant(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	ctx := context.Background()
	if _, err := mem.CreateDev(ctx, store.Dev{DevID: "d-silent", TeamID: "eng", Status: "active"}); err != nil {
		t.Fatalf("create dev: %v", err)
	}
	// A second device that DID report, converged and clean.
	if _, err := mem.CreateDev(ctx, store.Dev{DevID: "d-good", TeamID: "eng", Status: "active"}); err != nil {
		t.Fatalf("create dev: %v", err)
	}
	if _, err := mem.UpsertReport(ctx, store.Report{
		DevID: "d-good", Rev: "rev1", GeneratedAt: time.Date(2026, 7, 12, 10, 0, 0, 0, time.UTC),
		Fields:    map[string]any{},
		Reconcile: &policy.ReconcileBrief{Converged: true},
	}); err != nil {
		t.Fatalf("upsert report: %v", err)
	}

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/compliance")
	rows, _ := out["devices"].([]any)
	got := map[string]string{}
	for _, r := range rows {
		m := r.(map[string]any)
		got[m["dev_id"].(string)] = m["status"].(string)
	}
	if got["d-silent"] != "unknown" {
		t.Errorf("a device that never reported is %q, want \"unknown\" — silence is not compliance", got["d-silent"])
	}
	if got["d-good"] != "compliant" {
		t.Errorf("a converged, clean device is %q, want \"compliant\"", got["d-good"])
	}
	if out["devs_unreported"] != float64(1) {
		t.Errorf("devs_unreported = %v, want 1", out["devs_unreported"])
	}
}

// TestFleetCompliance_ViolationSurfacesKindNotDetail: the fleet row names the
// violation KIND. Detail is device-authored free text; echoing it into an org-wide
// view widens the blast radius of one device's mistake.
func TestFleetCompliance_ViolationSurfacesKindNotDetail(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	ctx := context.Background()
	if _, err := mem.CreateDev(ctx, store.Dev{DevID: "d-bad", TeamID: "eng", Status: "active"}); err != nil {
		t.Fatalf("create dev: %v", err)
	}
	if _, err := mem.UpsertReport(ctx, store.Report{
		DevID: "d-bad", Rev: "rev1", GeneratedAt: time.Date(2026, 7, 12, 10, 0, 0, 0, time.UTC),
		Fields: map[string]any{},
		Reconcile: &policy.ReconcileBrief{
			Violations: []policy.Violation{{Kind: "sensitive-work-on-personal-auth", Detail: "matched glob /Users/secret/**"}},
		},
	}); err != nil {
		t.Fatalf("upsert report: %v", err)
	}

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/compliance")
	rows, _ := out["devices"].([]any)
	if len(rows) != 1 {
		t.Fatalf("devices = %d, want 1", len(rows))
	}
	row := rows[0].(map[string]any)
	if row["status"] != "noncompliant" {
		t.Errorf("status = %v, want noncompliant", row["status"])
	}
	detail, _ := row["detail"].(string)
	if detail != "sensitive-work-on-personal-auth" {
		t.Errorf("detail = %q, want the violation KIND alone", detail)
	}
	if detail == "matched glob /Users/secret/**" {
		t.Error("the fleet view echoed a device-authored violation detail verbatim")
	}
}

// TestEnrollFunnel_OmitsTheMintedStage: enrollment tokens are single-use and stored
// by hash, so "how many were ever minted" is NOT recoverable — only how many are
// still outstanding. A funnel that showed outstanding-as-minted would SHRINK every
// time someone enrolled, which inverts the meaning of the chart it feeds.
func TestEnrollFunnel_OmitsTheMintedStage(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedMeasuredDev(t, mem, "d-ok", true, false, realSeries()) // enrolled + reporting

	out := measuredGet(t, ts, ts.URL, "/v1/enroll/funnel")
	stages, _ := out["stages"].([]any)
	seen := map[string]float64{}
	for _, s := range stages {
		m := s.(map[string]any)
		seen[m["stage"].(string)] = m["count"].(float64)
	}
	if _, present := seen["minted"]; present {
		t.Fatalf("the funnel served a \"minted\" stage — that count is not recoverable: %v", stages)
	}
	if seen["enrolled"] != 1 || seen["reporting"] != 1 {
		t.Errorf("stages = %v, want enrolled=1 reporting=1", seen)
	}
	if seen["converged"] != 0 {
		t.Errorf("converged = %v, want 0 (the report carries no reconcile brief)", seen["converged"])
	}
}
