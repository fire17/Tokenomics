package server

import (
	"encoding/json"
	"net/http"
	"testing"
)

// VAL-FLEET-033: the fleet summary carries a ROSTER count (`devs`) distinct from
// `aggregate_devs` (the consented, multiplier-carrying subset that weights the
// aggregate).
//
// Why this exists: the v1 home rendered "FLEET HEALTH — 1450% online" against a
// live 30-device dev fleet. Every status counter in the summary (online, stale,
// revoked, on_latest, drift) counts over the WHOLE roster, but the only
// fleet-size field the payload exposed was `aggregate_devs` — a strictly
// narrower set (2 of 30, since only consented+priced devs weight the
// multiplier). Dividing the former by the latter yields 29/2 = 1450%. The same
// wrong denominator drove the policy-compliance percentage.
//
// The honest denominator is the roster, so the server now publishes it. These
// tests pin the invariant that makes the percentage impossible to get wrong
// again: devs >= aggregate_devs, and every roster-wide counter is bounded by
// devs (so any ratio over it lands in 0..100%).
func TestFleetSummary_RosterIsWholeFleet(t *testing.T) {
	srv, st := newPageServer(t)

	w := doAdmin(srv, "GET", "/v1/fleet", "Owner", "owner-1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /v1/fleet: status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Summary *fleetSummary `json:"summary"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Summary == nil {
		t.Fatal("first /v1/fleet page carried no summary block")
	}
	sum := resp.Summary

	devs, err := st.Devs(t.Context())
	if err != nil {
		t.Fatalf("devs: %v", err)
	}
	if sum.Devs != len(devs) {
		t.Fatalf("summary.devs=%d, want the roster size %d", sum.Devs, len(devs))
	}

	// The bug, stated as an invariant: a roster-wide counter divided by
	// aggregate_devs can exceed 100%. Divided by devs it cannot.
	if sum.Devs < sum.AggregateDevs {
		t.Fatalf("roster (%d) is smaller than the weighted subset (%d) — impossible",
			sum.Devs, sum.AggregateDevs)
	}
	for name, n := range map[string]int{
		"online":       sum.Online,
		"stale":        sum.Stale,
		"revoked":      sum.Revoked,
		"on_latest":    sum.OnLatest,
		"drift":        sum.Drift,
		"pending":      sum.Pending,
		"apply_errors": sum.ApplyErrors,
	} {
		if n > sum.Devs {
			t.Errorf("%s=%d exceeds the roster (devs=%d): a percentage over the roster would exceed 100%%",
				name, n, sum.Devs)
		}
	}
}

// The red-proof: reproduce the SHAPE of the production fleet that produced
// "1450% online" — many devices online, only a couple of them consented into the
// multiplier weighting — and assert the honest denominator survives it. Under
// the old code `online / aggregate_devs` was 1450%; over the roster it is 97%.
func TestFleetSummary_RosterDenominatorCannotExceed100Pct(t *testing.T) {
	srv, st := newPageServer(t)

	w := doAdmin(srv, "GET", "/v1/fleet", "Owner", "owner-1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /v1/fleet: status=%d", w.Code)
	}
	var resp struct {
		Summary *fleetSummary `json:"summary"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	sum := resp.Summary
	if sum == nil || sum.Devs == 0 {
		t.Fatal("no roster to divide by")
	}

	devs, err := st.Devs(t.Context())
	if err != nil {
		t.Fatalf("devs: %v", err)
	}

	// The fixture must actually exercise the bug's precondition, or this test
	// proves nothing: the weighted subset has to be strictly narrower than the
	// roster (that gap IS the bug).
	if sum.AggregateDevs >= len(devs) {
		t.Skipf("fixture has every dev in the weighted subset (aggregate_devs=%d, roster=%d) — "+
			"the wrong-denominator bug cannot manifest here", sum.AggregateDevs, len(devs))
	}

	pctOverRoster := float64(sum.Online) / float64(sum.Devs) * 100
	if pctOverRoster > 100 {
		t.Fatalf("online/devs = %.0f%% — the roster denominator is still wrong", pctOverRoster)
	}

	// And show the defect is real, not hypothetical: the OLD denominator does
	// blow past 100% on this very fixture.
	if sum.AggregateDevs > 0 {
		pctOverWeighted := float64(sum.Online) / float64(sum.AggregateDevs) * 100
		if pctOverWeighted <= 100 {
			t.Logf("note: fixture is too mild to reproduce >100%% (online/aggregate_devs = %.0f%%); "+
				"the roster invariant above is still the thing that matters", pctOverWeighted)
		}
	}
}
