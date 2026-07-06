package applyplan

import (
	"encoding/json"
	"testing"
	"time"

	"tokenomics/internal/core/policy"
)

var fixedNow = time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)

// VAL-RECONCILE-001: Plan is a pure deterministic diff — Steps sorted by RecID,
// Action = ensure (required && !present) / forbid (forbidden && present) / noop.
// Proven by a golden over a mixed fixture PLUS a determinism check (repeated
// calls are byte-identical and RecID-sorted).
func TestPlan_Golden_And_Deterministic(t *testing.T) {
	// Deliberately UNSORTED policy order so the RecID sort is observable.
	pol := mkPolicy(
		"2026-07-02T1",
		tool{id: "zeta", state: policy.StateRequired},   // absent → ensure
		tool{id: "alpha", state: policy.StateForbidden}, // present → forbid
		tool{id: "mid", state: policy.StateOptional},    // present → noop
		tool{id: "beta", state: policy.StateRequired},   // present → noop (converged)
	)
	snap := mkSnap(
		entry{id: "alpha", present: true},
		entry{id: "beta", present: true},
		entry{id: "mid", present: true},
		// zeta absent from catalog entirely → not present
	)

	got := Plan(pol, snap, fixedNow)

	// Steps must be RecID-sorted.
	wantOrder := []string{"alpha", "beta", "mid", "zeta"}
	if len(got.Steps) != len(wantOrder) {
		t.Fatalf("got %d steps, want %d", len(got.Steps), len(wantOrder))
	}
	for i, id := range wantOrder {
		if got.Steps[i].RecID != id {
			t.Errorf("step[%d].RecID = %q, want %q (not RecID-sorted)", i, got.Steps[i].RecID, id)
		}
	}
	// Action classification.
	byID := map[string]Step{}
	for _, s := range got.Steps {
		byID[s.RecID] = s
	}
	assertAction(t, byID["zeta"], ActionEnsure, "desired-absent")
	assertAction(t, byID["alpha"], ActionForbid, "forbidden-present")
	assertAction(t, byID["mid"], ActionNoop, "compliant")
	assertAction(t, byID["beta"], ActionNoop, "compliant")
	if got.Actionable != 2 {
		t.Errorf("Actionable = %d, want 2 (ensure zeta + forbid alpha)", got.Actionable)
	}
	if got.PolicyRev != "2026-07-02T1" {
		t.Errorf("PolicyRev = %q, want the policy rev", got.PolicyRev)
	}

	// Determinism: repeated calls are byte-identical.
	b1, _ := json.Marshal(Plan(pol, snap, fixedNow))
	b2, _ := json.Marshal(Plan(pol, snap, fixedNow.Add(time.Hour))) // different now → same diff
	if string(b1) != string(b2) {
		t.Errorf("Plan not deterministic / time-dependent:\n%s\n%s", b1, b2)
	}

	// Golden of the JSON encoding.
	pretty, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	checkGolden(t, "plan_mixed.golden", pretty)
}

func assertAction(t *testing.T, s Step, action Action, reason string) {
	t.Helper()
	if s.Action != action {
		t.Errorf("%s: Action = %q, want %q", s.RecID, s.Action, action)
	}
	if s.Reason != reason {
		t.Errorf("%s: Reason = %q, want %q", s.RecID, s.Reason, reason)
	}
}

// VAL-RECONCILE-002: Plan is idempotent on a converged snapshot — every step is
// noop and Actionable==0.
func TestPlan_Idempotent_Converged(t *testing.T) {
	pol := mkPolicy(
		"r",
		tool{id: "a", state: policy.StateRequired},  // present → noop
		tool{id: "b", state: policy.StateOptional},  // absent → noop (optional never enforced)
		tool{id: "c", state: policy.StateForbidden}, // absent → noop (forbidden absent is fine)
	)
	snap := mkSnap(
		entry{id: "a", present: true},
		entry{id: "b", present: false},
		entry{id: "c", present: false},
	)
	got := Plan(pol, snap, fixedNow)
	if got.Actionable != 0 {
		t.Errorf("Actionable = %d, want 0 on a converged snapshot", got.Actionable)
	}
	for _, s := range got.Steps {
		if s.Action != ActionNoop {
			t.Errorf("%s: Action = %q, want noop on a converged snapshot", s.RecID, s.Action)
		}
	}
	// Re-running the plan yields the same all-noop result (idempotent).
	again := Plan(pol, snap, fixedNow)
	b1, _ := json.Marshal(got)
	b2, _ := json.Marshal(again)
	if string(b1) != string(b2) {
		t.Errorf("Plan not idempotent on converged input")
	}
}

// VAL-RECONCILE-003: ActiveSets derives (current, desired) — current is detected
// presence; desired forces required ON and forbidden OFF. Exhaustive table over
// {required,forbidden,optional} × {present,absent}.
func TestActiveSets_Table(t *testing.T) {
	cases := []struct {
		id          string
		state       policy.State
		present     bool
		wantCurrent bool
		wantDesired bool
	}{
		{"req_present", policy.StateRequired, true, true, true},
		{"req_absent", policy.StateRequired, false, false, true},   // forced on
		{"forb_present", policy.StateForbidden, true, true, false}, // forced off
		{"forb_absent", policy.StateForbidden, false, false, false},
		{"opt_present", policy.StateOptional, true, true, true},   // tracks detection
		{"opt_absent", policy.StateOptional, false, false, false}, // tracks detection
	}
	var tools []tool
	var entries []entry
	for _, c := range cases {
		tools = append(tools, tool{id: c.id, state: c.state})
		entries = append(entries, entry{id: c.id, present: c.present})
	}
	pol := mkPolicy("r", tools...)
	snap := mkSnap(entries...)

	current, desired := ActiveSets(pol, snap)
	for _, c := range cases {
		if current[c.id] != c.wantCurrent {
			t.Errorf("%s: current = %v, want %v", c.id, current[c.id], c.wantCurrent)
		}
		if desired[c.id] != c.wantDesired {
			t.Errorf("%s: desired = %v, want %v", c.id, desired[c.id], c.wantDesired)
		}
	}
}

// A policy id absent from the catalog still appears in both maps (at false current,
// desired per state) so an unknown id is visible, not silently dropped.
func TestActiveSets_UnknownPolicyID(t *testing.T) {
	pol := mkPolicy("r", tool{id: "ghost", state: policy.StateRequired})
	snap := mkSnap() // empty catalog
	current, desired := ActiveSets(pol, snap)
	if _, ok := current["ghost"]; !ok {
		t.Errorf("current missing unknown policy id")
	}
	if current["ghost"] != false {
		t.Errorf("unknown id current = true, want false")
	}
	if desired["ghost"] != true {
		t.Errorf("required unknown id desired = false, want true (forced on)")
	}
}

// VAL-RECONCILE evidence: Plan build < 1ms for a realistic policy (≤100 recs).
func TestPlan_Under1ms(t *testing.T) {
	if testing.Short() {
		t.Skip("timing check skipped in -short")
	}
	var tools []tool
	var entries []entry
	for i := 0; i < 100; i++ {
		id := "rec" + itoa(i)
		st := policy.StateRequired
		switch i % 3 {
		case 0:
			st = policy.StateForbidden
		case 1:
			st = policy.StateOptional
		}
		tools = append(tools, tool{id: id, state: st})
		entries = append(entries, entry{id: id, present: i%2 == 0})
	}
	pol := mkPolicy("r", tools...)
	snap := mkSnap(entries...)

	// warm
	_ = Plan(pol, snap, fixedNow)
	const iters = 200
	start := time.Now()
	for i := 0; i < iters; i++ {
		_ = Plan(pol, snap, fixedNow)
	}
	per := time.Since(start) / iters
	if per > time.Millisecond {
		t.Errorf("Plan p-avg = %v/op, want < 1ms (100 recs)", per)
	}
	t.Logf("Plan avg = %v/op over %d recs", per, len(tools))
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}
