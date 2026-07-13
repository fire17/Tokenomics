package recoverride_test

import (
	"testing"
	"time"

	"tokenomics/internal/core/recoverride"
	"tokenomics/internal/core/snapshot"
)

func TestDetectedStatus(t *testing.T) {
	if got := recoverride.DetectedStatus(snapshot.CatalogEntry{Present: true}); got != recoverride.StatusActive {
		t.Errorf("present rec detected = %q, want active", got)
	}
	if got := recoverride.DetectedStatus(snapshot.CatalogEntry{Present: false}); got != recoverride.StatusNotInstalled {
		t.Errorf("absent rec detected = %q, want not-installed", got)
	}
}

func TestResolveProvenance(t *testing.T) {
	// No override: effective == detected, origin detected, detection preserved.
	e := recoverride.Resolve("r", recoverride.StatusActive, nil)
	if e.Effective != recoverride.StatusActive || e.Origin != recoverride.OriginDetected || e.Override != nil {
		t.Errorf("no-override resolve wrong: %+v", e)
	}

	// Override wins for effective; detected is still the honest detected value.
	ov := &recoverride.Override{Status: recoverride.StatusNotInstalled, Source: recoverride.SourceUser, SetAt: "2026-07-04T00:00:00Z"}
	e = recoverride.Resolve("r", recoverride.StatusActive, ov)
	if e.Detected != recoverride.StatusActive {
		t.Errorf("detected clobbered by override: %q", e.Detected)
	}
	if e.Effective != recoverride.StatusNotInstalled {
		t.Errorf("override did not win: effective = %q", e.Effective)
	}
	if e.Origin != recoverride.OriginUser {
		t.Errorf("origin = %q, want user", e.Origin)
	}
	if e.Override == nil || e.Override.Status != recoverride.StatusNotInstalled {
		t.Errorf("override not carried: %+v", e.Override)
	}
}

func TestMergeAndActiveSet(t *testing.T) {
	catalog := []snapshot.CatalogEntry{
		{ID: "a", Present: true},  // detected active
		{ID: "b", Present: false}, // detected not-installed
		{ID: "c", Present: true},  // detected active, will be user-deactivated
		{ID: "d", Present: false}, // detected not-installed, will be user-activated
	}
	var s recoverride.Store
	now := time.Now()
	if err := s.Set("c", recoverride.StatusAvailable, now); err != nil { // active → available (drop from set)
		t.Fatal(err)
	}
	if err := s.Set("d", recoverride.StatusActive, now); err != nil { // not-installed → active (add to set)
		t.Fatal(err)
	}

	merged := recoverride.Merge(catalog, s)
	if len(merged) != 4 {
		t.Fatalf("merge len = %d", len(merged))
	}
	// Order preserved.
	for i, id := range []string{"a", "b", "c", "d"} {
		if merged[i].ID != id {
			t.Errorf("merge[%d].ID = %q, want %q", i, merged[i].ID, id)
		}
	}
	// Origins.
	if merged[0].Origin != recoverride.OriginDetected || merged[2].Origin != recoverride.OriginUser {
		t.Errorf("origins wrong: %q %q", merged[0].Origin, merged[2].Origin)
	}

	on := recoverride.ActiveSet(merged)
	// a stays active (detected), c dropped (override available), d added (override active), b off.
	want := map[string]bool{"a": true, "d": true}
	if len(on) != len(want) {
		t.Fatalf("active set = %v, want %v", on, want)
	}
	for id := range want {
		if !on[id] {
			t.Errorf("expected %q active", id)
		}
	}
	if on["b"] || on["c"] {
		t.Errorf("b/c should not be active: %v", on)
	}
}

// Detection honesty survives the override merge: an UNPROBED rec's "not-installed"
// is an unproven absence, and Merge carries that typed flag through so no consumer
// renders it as a measured fact. The status vocabulary is unchanged (the flag is
// additive), so the active set and the economics are untouched.
func TestMerge_CarriesUnprobeableThrough(t *testing.T) {
	cat := []snapshot.CatalogEntry{
		{ID: "probed-absent", Present: false},
		{ID: "unprobed", Present: false, Unprobeable: true, UnprobedReason: "no probe exists"},
		{ID: "probed-present", Present: true},
	}
	got := recoverride.Merge(cat, recoverride.Store{})
	if len(got) != 3 {
		t.Fatalf("merge dropped entries: %+v", got)
	}
	if got[0].Unprobeable || got[2].Unprobeable {
		t.Error("a probed rec was marked unprobeable")
	}
	if !got[1].Unprobeable || got[1].UnprobedReason == "" {
		t.Fatal("the unprobed rec lost its honesty flag in the merge — its absence now reads as proven")
	}
	// Vocabulary and active-set semantics unchanged: unprobed still resolves to
	// not-installed and is NOT active.
	if got[1].Detected != recoverride.StatusNotInstalled || got[1].Active() {
		t.Errorf("unprobed rec changed status semantics: detected=%q active=%v", got[1].Detected, got[1].Active())
	}
	if got[2].Detected != recoverride.StatusActive || !got[2].Active() {
		t.Errorf("probed-present rec regressed: %+v", got[2])
	}
}
