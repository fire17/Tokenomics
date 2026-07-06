package perfbudget

import (
	"testing"
	"time"
)

// VAL-TEST-009: Check's comparison direction is a pure function of Kind, and a
// >10% regression turns it red while a within-tolerance value passes.
func TestCheck_LatencyCap(t *testing.T) {
	b := Budget{Name: "x", Kind: LatencyCap, Max: 100 * time.Millisecond}
	// within tolerance (<=110ms) passes
	if err := Check(b, Observation{Dur: 108 * time.Millisecond}); err != nil {
		t.Errorf("108ms should pass a 100ms cap (+10%%): %v", err)
	}
	// >10% over the cap fails
	if err := Check(b, Observation{Dur: 120 * time.Millisecond}); err == nil {
		t.Error("120ms must fail a 100ms cap (+10% = 110ms)")
	}
}

func TestCheck_RSSCap(t *testing.T) {
	b := Budget{Name: "rss", Kind: RSSCap, Bytes: 50 << 20}
	if err := Check(b, Observation{Bytes: 54 << 20}); err != nil {
		t.Errorf("54MB should pass a 50MB cap (+10%%): %v", err)
	}
	if err := Check(b, Observation{Bytes: 60 << 20}); err == nil {
		t.Error("60MB must fail a 50MB cap (+10% = 55MB)")
	}
}

func TestCheck_ThroughputFloor(t *testing.T) {
	b := Budget{Name: "tput", Kind: ThroughputFloor, Bytes: 50_000_000}
	// a FLOOR: observed must be >= budget (with -10% slack)
	if err := Check(b, Observation{BytesPerSec: 46_000_000}); err != nil {
		t.Errorf("46MB/s should pass a 50MB/s floor (-10%% = 45MB/s): %v", err)
	}
	if err := Check(b, Observation{BytesPerSec: 40_000_000}); err == nil {
		t.Error("40MB/s must fail a 50MB/s floor (-10% = 45MB/s)")
	}
}

// VAL-TEST-010: Phase1/Phase3 partition the registry; Phase-3 budgets are never
// in the measured set.
func TestRegistry_PhasePartition(t *testing.T) {
	r := &Registry{Budgets: []Budget{
		{Name: "a", Phase: 1},
		{Name: "b", Phase: 3},
		{Name: "c", Phase: 1},
	}}
	if len(r.Phase1()) != 2 {
		t.Errorf("Phase1 = %d, want 2", len(r.Phase1()))
	}
	if len(r.Phase3()) != 1 || r.Phase3()[0].Name != "b" {
		t.Errorf("Phase3 = %v, want [b]", r.Phase3())
	}
	if _, ok := r.Get("c"); !ok {
		t.Error("Get(c) not found")
	}
}
