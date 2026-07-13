package server

import (
	"fmt"
	"testing"

	"tokenomics/internal/core/snapshot"
)

// The W-ANOM honesty suite (VAL-ANOM-001..006). AN ANOMALY IS AN ACCUSATION: every
// test below pins one way this endpoint could name a day that nobody actually spent
// money on — coercing the fixture's malformed series, laundering a synthetic report
// into a spike, letting the engine's zero-fill padding drag the baseline until an
// ordinary day looks anomalous, deriving from a device that never consented, or
// serving a silent [] that reads as "all clear" when the truth is "nothing measured".

// anomDay builds one measured day (non-zero tokens, so fleetDaily does not treat it
// as engine padding).
func anomDay(date string, usd float64) snapshot.DailyPoint {
	return snapshot.DailyPoint{Date: date, Tokens: 1_000_000, CostUSD: usd}
}

// anomPad builds one engine-padded day: the 14-day window's zero-fill. A real member
// of the series, and NOT a measured trough.
func anomPad(date string) snapshot.DailyPoint {
	return snapshot.DailyPoint{Date: date, Tokens: 0, CostUSD: 0}
}

// anomSeries lays costs onto consecutive days of 2026-07 (day i → 2026-07-0i+1).
// A cost of exactly 0 becomes a padded day.
func anomSeries(costs ...float64) []snapshot.DailyPoint {
	pts := make([]snapshot.DailyPoint, 0, len(costs))
	for i, c := range costs {
		date := fmt.Sprintf("2026-07-%02d", i+1)
		if c == 0 {
			pts = append(pts, anomPad(date))
			continue
		}
		pts = append(pts, anomDay(date, c))
	}
	return pts
}

// baselineOf pulls the STATED baseline block. An endpoint that flags days without
// publishing the statistic it judged them by hands the reader a number they cannot
// argue with — so its absence is itself a failure.
func baselineOf(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	b, ok := out["baseline"].(map[string]any)
	if !ok {
		t.Fatalf("response carries no baseline block — the z-scores are unarguable: %v", out)
	}
	return b
}

func pointsOf(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, present := out["points"]
	if !present || raw == nil {
		t.Fatalf("points is null/absent — an anomaly rail must always be an explicit list: %v", out)
	}
	arr, ok := raw.([]any)
	if !ok {
		t.Fatalf("points is not a list: %v", raw)
	}
	out2 := make([]map[string]any, 0, len(arr))
	for _, p := range arr {
		out2 = append(out2, p.(map[string]any))
	}
	return out2
}

// TestFleetAnomalies_PlantedSpikeIsFlaggedWithStatedBaseline: the endpoint's actual
// job. A 20× day sits in a nine-day baseline of ordinary spend; it must be flagged,
// and the response must STATE the statistic (median + MAD), its parameters and the
// sample it was computed over.
func TestFleetAnomalies_PlantedSpikeIsFlaggedWithStatedBaseline(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	// nine ordinary days, then the spike on 2026-07-10.
	seedMeasuredDev(t, mem, "d-ok", true, false,
		anomSeries(3.0, 3.2, 2.8, 3.1, 2.9, 3.0, 3.05, 2.95, 3.1, 60.0))

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/anomalies")
	pts := pointsOf(t, out)
	if len(pts) != 1 {
		t.Fatalf("points = %d, want exactly 1 (the planted spike): %v", len(pts), pts)
	}
	p := pts[0]
	if p["t"] != "2026-07-10" {
		t.Errorf("flagged day = %v, want 2026-07-10 (the spike)", p["t"])
	}
	if p["usd"] != float64(60) {
		t.Errorf("usd = %v, want 60", p["usd"])
	}
	if z, _ := p["z"].(float64); z < anomalyThresholdZ {
		t.Errorf("z = %v, want >= %v (it must clear the stated bar)", z, anomalyThresholdZ)
	}
	if lbl, _ := p["label"].(string); lbl == "" {
		t.Error("the flagged day carries no label — an accusation with no derivation")
	}

	b := baselineOf(t, out)
	if b["dispersion_kind"] != "mad" {
		t.Errorf("dispersion_kind = %v, want \"mad\" (a mean+stddev baseline would be dragged by the very spike it hunts)", b["dispersion_kind"])
	}
	if med, _ := b["median_usd"].(float64); med < 2.9 || med > 3.2 {
		t.Errorf("median_usd = %v, want ~3.0 — the spike must NOT drag the baseline", med)
	}
	if b["days_considered"] != float64(10) {
		t.Errorf("days_considered = %v, want 10", b["days_considered"])
	}
	if b["threshold_z"] != anomalyThresholdZ {
		t.Errorf("threshold_z = %v, want %v (the bar must be published)", b["threshold_z"], anomalyThresholdZ)
	}
	if stat, _ := b["statistic"].(string); stat == "" {
		t.Error("the baseline statistic is not stated")
	}
}

// TestFleetAnomalies_FlatBaselineSpikeStillFlags is the divide-by-zero trap. Nine
// IDENTICAL days plus a spike collapse the MAD to exactly 0; the naive modified
// z-score divides by zero and the endpoint silently misses the one day it exists to
// catch. The documented mean-absolute-deviation fallback must engage, and SAY so.
func TestFleetAnomalies_FlatBaselineSpikeStillFlags(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedMeasuredDev(t, mem, "d-flat", true, false,
		anomSeries(3.0, 3.0, 3.0, 3.0, 3.0, 3.0, 3.0, 3.0, 3.0, 60.0))

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/anomalies")
	pts := pointsOf(t, out)
	if len(pts) != 1 {
		t.Fatalf("points = %d, want 1 — the MAD collapsed to zero and the spike was lost: %v", len(pts), pts)
	}
	if pts[0]["t"] != "2026-07-10" {
		t.Errorf("flagged day = %v, want 2026-07-10", pts[0]["t"])
	}
	b := baselineOf(t, out)
	if b["dispersion_kind"] != "mean_abs_dev" {
		t.Errorf("dispersion_kind = %v, want \"mean_abs_dev\" (the fallback must be disclosed, not silent)", b["dispersion_kind"])
	}
}

// TestFleetAnomalies_NoDispersionFlagsNothing: a baseline with zero spread cannot
// judge anything deviant. Dividing by it would give every day an infinite z and flag
// the whole fleet at once.
func TestFleetAnomalies_NoDispersionFlagsNothing(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedMeasuredDev(t, mem, "d-same", true, false, anomSeries(3.0, 3.0, 3.0, 3.0, 3.0))

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/anomalies")
	if pts := pointsOf(t, out); len(pts) != 0 {
		t.Fatalf("identical days produced %d anomalies: %v", len(pts), pts)
	}
	b := baselineOf(t, out)
	if b["dispersion_kind"] != "none" {
		t.Errorf("dispersion_kind = %v, want \"none\"", b["dispersion_kind"])
	}
	if note, _ := out["note"].(string); note == "" {
		t.Error("a no-dispersion result must say WHY nothing was flagged")
	}
}

// TestFleetAnomalies_MalformedSeriesContributesNothingAndIsDisclosed: store.Seed()
// writes []int{1,2,3} under the daily-series key unconditionally, so every live server
// holds a malformed series. A reader that coerced it would invent three days of usage
// out of a fixture — and those three fake days would join the BASELINE, moving the bar
// every real day is judged against.
func TestFleetAnomalies_MalformedSeriesContributesNothingAndIsDisclosed(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedMeasuredDev(t, mem, "d-good", true, false, anomSeries(3.0, 3.2, 2.8, 3.1, 2.9))
	seedMeasuredDev(t, mem, "d-bad", true, false, []int{1, 2, 3}) // the fixture's shape

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/anomalies")
	b := baselineOf(t, out)
	if b["days_considered"] != float64(5) {
		t.Fatalf("days_considered = %v, want 5 — the malformed fixture series was coerced into the baseline", b["days_considered"])
	}
	cov := coverageOf(t, out)
	if cov["devs_malformed"] != float64(1) {
		t.Errorf("devs_malformed = %v, want 1 (the drop must be disclosed, not silent)", cov["devs_malformed"])
	}
	if cov["devs_with_series"] != float64(1) {
		t.Errorf("devs_with_series = %v, want 1", cov["devs_with_series"])
	}
	if pts := pointsOf(t, out); len(pts) != 0 {
		t.Errorf("ordinary days were flagged as anomalies: %v", pts)
	}
}

// TestFleetAnomalies_ZeroFilledPaddingDoesNotManufactureAnAnomaly — RED-PROOFED. The
// engine pads the 14-day window with zero days so the x-axis stays stable. Feeding that
// padding into the baseline drags the median toward $0, and then every ORDINARY day
// stands σ above "normal" — anomalies manufactured out of days nobody measured. The
// padding must be excluded from the baseline (and never flagged as a "$0 drop").
func TestFleetAnomalies_ZeroFilledPaddingDoesNotManufactureAnAnomaly(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	// 8 padded days, then 6 ordinary measured days (~$3) — no anomaly exists here.
	seedMeasuredDev(t, mem, "d-pad", true, false,
		anomSeries(0, 0, 0, 0, 0, 0, 0, 0, 3.0, 3.1, 2.9, 3.2, 2.8, 3.0))

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/anomalies")
	if pts := pointsOf(t, out); len(pts) != 0 {
		t.Fatalf("zero-fill padding manufactured %d anomalies out of ordinary days: %v", len(pts), pts)
	}
	b := baselineOf(t, out)
	if b["days_considered"] != float64(6) {
		t.Errorf("days_considered = %v, want 6 — the padded days entered the baseline", b["days_considered"])
	}
	if b["zero_filled_days_excluded"] != float64(8) {
		t.Errorf("zero_filled_days_excluded = %v, want 8 (the exclusion must be visible)", b["zero_filled_days_excluded"])
	}
	if med, _ := b["median_usd"].(float64); med < 2.9 || med > 3.2 {
		t.Errorf("median_usd = %v, want ~3.0 — padding dragged the baseline toward $0", med)
	}
}

// TestFleetAnomalies_SyntheticReportNeverProducesAnAnomaly — RED-PROOFED (VAL-RCPT-008).
// store.Seed() runs unconditionally, so a live server always holds fixture reports, and
// a fixture's series is PERFECTLY WELL-FORMED — nothing about its shape betrays it, only
// the persisted taint marker does. An anomaly derived from it is a fabricated accusation
// against an engineer whose real spend was never measured at all.
func TestFleetAnomalies_SyntheticReportNeverProducesAnAnomaly(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedMeasuredDev(t, mem, "d-synth", true, true, // taint = true; a screaming spike
		anomSeries(3.0, 3.2, 2.8, 3.1, 2.9, 3.0, 3.05, 2.95, 3.1, 900.0))

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/anomalies")
	if pts := pointsOf(t, out); len(pts) != 0 {
		t.Fatalf("a SYNTHETIC report produced %d anomalies — fabricated accusations: %v", len(pts), pts)
	}
	if out["sample_empty"] != true {
		t.Errorf("sample_empty = %v, want true (the only report was synthetic — nothing was measured)", out["sample_empty"])
	}
	cov := coverageOf(t, out)
	if cov["reports_synthetic_excluded"] != float64(1) {
		t.Errorf("reports_synthetic_excluded = %v, want 1 (excluded rows are counted, not dropped silently)",
			cov["reports_synthetic_excluded"])
	}
}

// TestFleetAnomalies_UnconsentedDeviceContributesNothing: usage consent gates
// DERIVATION, not just collection. Naming a device's spend day anomalous is a
// derivation over data we were never allowed to derive from.
func TestFleetAnomalies_UnconsentedDeviceContributesNothing(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedMeasuredDev(t, mem, "d-noconsent", false, false,
		anomSeries(3.0, 3.2, 2.8, 3.1, 2.9, 3.0, 3.05, 2.95, 3.1, 900.0))

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/anomalies")
	if pts := pointsOf(t, out); len(pts) != 0 {
		t.Fatalf("an unconsented device's spend was judged anyway: %v", pts)
	}
	cov := coverageOf(t, out)
	if cov["devs_total"] != float64(1) || cov["devs_consented"] != float64(0) {
		t.Errorf("coverage = %v, want 1 total / 0 consented (the gap must be visible)", cov)
	}
}

// TestFleetAnomalies_ThinSampleIsNotAnAllClear: a median/MAD baseline over 1–3 days is
// noise wearing a statistic's name — whichever day was busiest becomes "the anomaly".
// Below the floor nothing is flagged, and the response says the sample was too thin
// rather than implying the fleet is clean.
func TestFleetAnomalies_ThinSampleIsNotAnAllClear(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedMeasuredDev(t, mem, "d-thin", true, false, anomSeries(3.0, 90.0)) // 2 measured days

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/anomalies")
	if pts := pointsOf(t, out); len(pts) != 0 {
		t.Fatalf("a 2-day sample produced %d anomalies: %v", len(pts), pts)
	}
	b := baselineOf(t, out)
	if b["days_considered"] != float64(2) || b["min_days_required"] != float64(anomalyMinDays) {
		t.Errorf("baseline = %v, want days_considered 2 / min_days_required %d", b, anomalyMinDays)
	}
	note, _ := out["note"].(string)
	if note == "" {
		t.Fatal("a thin sample returned no note — silence here reads as an all-clear")
	}
}

// TestFleetAnomalies_EmptyFleetIsHonestlyEmpty: zero usable devices must return an
// explicit empty list that SAYS the sample was empty. A silent [] on this endpoint reads
// as "we looked, everything is fine" — the most expensive false reassurance it can give.
func TestFleetAnomalies_EmptyFleetIsHonestlyEmpty(t *testing.T) {
	_, _, ts, _ := ringDeployHarness(t, ringDeployBase(t))

	out := measuredGet(t, ts, ts.URL, "/v1/fleet/anomalies")
	if pts := pointsOf(t, out); len(pts) != 0 {
		t.Fatalf("an empty fleet produced anomalies: %v", pts)
	}
	if out["sample_empty"] != true {
		t.Errorf("sample_empty = %v, want true", out["sample_empty"])
	}
	note, _ := out["note"].(string)
	if note == "" {
		t.Fatal("an empty sample returned no note — an empty rail with no explanation reads as an all-clear")
	}
	b := baselineOf(t, out)
	if b["days_considered"] != float64(0) {
		t.Errorf("days_considered = %v, want 0", b["days_considered"])
	}
}

// TestFleetAnomalies_DeterministicUnderPinnedClock: as_of comes from the server clock
// seam (Config.Now / TOKENOMICS_NOW), never time.Now — otherwise nothing about this
// endpoint is reproducible in a test or an audit.
func TestFleetAnomalies_DeterministicUnderPinnedClock(t *testing.T) {
	base := ringDeployBase(t)
	_, mem, ts, _ := ringDeployHarness(t, base)
	seedMeasuredDev(t, mem, "d-ok", true, false, anomSeries(3.0, 3.2, 2.8, 3.1, 2.9))

	first := measuredGet(t, ts, ts.URL, "/v1/fleet/anomalies")
	second := measuredGet(t, ts, ts.URL, "/v1/fleet/anomalies")
	want := base.UTC().Format("2006-01-02T15:04:05Z")
	if first["as_of"] != want {
		t.Errorf("as_of = %v, want %v (the pinned clock, not time.Now)", first["as_of"], want)
	}
	if first["as_of"] != second["as_of"] {
		t.Errorf("as_of drifted across two reads: %v vs %v", first["as_of"], second["as_of"])
	}
}
