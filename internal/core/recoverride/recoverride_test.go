package recoverride_test

import (
	"testing"
	"time"

	"tokenomics/internal/core/recoverride"
)

func TestValidStatus(t *testing.T) {
	cases := []struct {
		status string
		want   bool
	}{
		{recoverride.StatusNotInstalled, true},
		{recoverride.StatusAvailable, true},
		{recoverride.StatusActive, true},
		{"", false},
		{"auto", false},
		{"ACTIVE", false},
		{"installed", false},
	}
	for _, c := range cases {
		if got := recoverride.ValidStatus(c.status); got != c.want {
			t.Errorf("ValidStatus(%q) = %v, want %v", c.status, got, c.want)
		}
	}
}

// TestStoreRoundTrip proves an override survives Set → Save → Load with status,
// user provenance, and timestamp intact under a hermetic config dir.
func TestStoreRoundTrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	s, err := recoverride.Load()
	if err != nil {
		t.Fatalf("Load (missing) error: %v", err)
	}
	if len(s.Overrides) != 0 {
		t.Fatalf("expected empty store, got %d", len(s.Overrides))
	}

	now := time.Date(2026, 7, 4, 12, 0, 0, 0, time.UTC)
	if err := s.Set("cache-prompt", recoverride.StatusActive, now); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if _, err := recoverride.Save(s); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := recoverride.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	ov, ok := got.Get("cache-prompt")
	if !ok {
		t.Fatal("override lost across round-trip")
	}
	if ov.Status != recoverride.StatusActive {
		t.Errorf("status = %q, want %q", ov.Status, recoverride.StatusActive)
	}
	if ov.Source != recoverride.SourceUser {
		t.Errorf("source = %q, want %q", ov.Source, recoverride.SourceUser)
	}
	if ov.SetAt != "2026-07-04T12:00:00Z" {
		t.Errorf("set_at = %q, want RFC3339 UTC", ov.SetAt)
	}
}

func TestSetValidates(t *testing.T) {
	var s recoverride.Store
	if err := s.Set("x", "bogus", time.Now()); err == nil {
		t.Fatal("Set accepted an invalid status")
	}
	if err := s.Set("", recoverride.StatusActive, time.Now()); err == nil {
		t.Fatal("Set accepted an empty id")
	}
}

func TestSetReplacesAndClearReverts(t *testing.T) {
	var s recoverride.Store
	now := time.Date(2026, 7, 4, 0, 0, 0, 0, time.UTC)
	if err := s.Set("r", recoverride.StatusActive, now); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := s.Set("r", recoverride.StatusNotInstalled, now); err != nil {
		t.Fatalf("Set replace: %v", err)
	}
	if ov, _ := s.Get("r"); ov.Status != recoverride.StatusNotInstalled {
		t.Errorf("replace failed, status = %q", ov.Status)
	}
	if !s.Clear("r") {
		t.Error("Clear reported no removal for a present override")
	}
	if _, ok := s.Get("r"); ok {
		t.Error("override survived Clear")
	}
	if s.Clear("r") {
		t.Error("Clear of an absent id should be a no-op returning false")
	}
}

func TestIDsSorted(t *testing.T) {
	var s recoverride.Store
	now := time.Now()
	for _, id := range []string{"zeta", "alpha", "mu"} {
		if err := s.Set(id, recoverride.StatusAvailable, now); err != nil {
			t.Fatalf("Set %s: %v", id, err)
		}
	}
	got := s.IDs()
	want := []string{"alpha", "mu", "zeta"}
	if len(got) != len(want) {
		t.Fatalf("IDs len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("IDs[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}
