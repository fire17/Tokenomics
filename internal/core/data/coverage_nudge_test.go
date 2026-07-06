package data

import (
	"context"
	"testing"
	"time"

	"tokenomics/internal/core/registry"
)

// TestProviderIdentity covers the constructor + ID/DisplayName accessors on both
// providers (no external tools invoked).
func TestProviderIdentity(t *testing.T) {
	nat := NewNativeProvider()
	if nat.ID() != "native" {
		t.Errorf("native ID = %q, want native", nat.ID())
	}
	if nat.DisplayName() == "" {
		t.Errorf("native DisplayName should be non-empty")
	}
	if !nat.Available(context.Background()) {
		t.Errorf("native provider should always be available")
	}

	cc := NewCcusageProvider()
	if cc.ID() != "ccusage" {
		t.Errorf("ccusage ID = %q, want ccusage", cc.ID())
	}
	if cc.DisplayName() == "" {
		t.Errorf("ccusage DisplayName should be non-empty")
	}

	npx := NewNpxCcusageProvider()
	if len(npx.Command) == 0 || npx.Probe == nil {
		t.Errorf("npx provider should carry a Command and Probe")
	}
}

// TestCcusageDefaults covers command() and granularity() defaults and overrides.
func TestCcusageDefaults(t *testing.T) {
	// Defaults: empty command → "ccusage"; empty granularity → "daily".
	def := &CcusageProvider{}
	if got := def.command(); len(got) != 1 || got[0] != "ccusage" {
		t.Errorf("default command = %v, want [ccusage]", got)
	}
	if got := def.granularity(); got != "daily" {
		t.Errorf("default granularity = %q, want daily", got)
	}

	// Overrides.
	custom := &CcusageProvider{Command: []string{"npx", "ccusage"}, Granularity: "monthly"}
	if got := custom.command(); len(got) != 2 {
		t.Errorf("custom command = %v, want 2 elements", got)
	}
	if got := custom.granularity(); got != "monthly" {
		t.Errorf("custom granularity = %q, want monthly", got)
	}
}

// TestParseCcusagePeriod covers every branch: day, month, RFC3339 lastActivity
// fallback, and the unknown-label zero-time result.
func TestParseCcusagePeriod(t *testing.T) {
	if got := parseCcusagePeriod("2026-06-30", ""); !got.Equal(time.Date(2026, 6, 30, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("day parse = %v", got)
	}
	if got := parseCcusagePeriod("2026-06", ""); !got.Equal(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("month parse = %v", got)
	}
	// Unknown period but a valid RFC3339 lastActivity → uses lastActivity.
	la := "2026-06-15T12:00:00Z"
	want := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	if got := parseCcusagePeriod("session-abc", la); !got.Equal(want) {
		t.Errorf("lastActivity fallback = %v, want %v", got, want)
	}
	// Unknown period and unparseable lastActivity → zero time.
	if got := parseCcusagePeriod("session-abc", "not-a-time"); !got.IsZero() {
		t.Errorf("unknown label = %v, want zero", got)
	}
	// Unknown period, empty lastActivity → zero time.
	if got := parseCcusagePeriod("session-abc", ""); !got.IsZero() {
		t.Errorf("no lastActivity = %v, want zero", got)
	}
}

// TestNativeProvider_NoCache exercises the non-caching Records/Usage path with
// roots pointed at empty temp dirs (no real $HOME scan), covering the
// caching-off branch and Usage's window filter.
func TestNativeProvider_NoCache(t *testing.T) {
	empty := t.TempDir()
	p := &NativeProvider{ClaudeRoots: []string{empty}, CodexRoots: []string{empty}}
	// resolveCacheDir reports "not caching" when caching is off, so Records parses
	// straight through with no cache levels.
	if _, ok := p.resolveCacheDir(); ok {
		t.Errorf("resolveCacheDir with caching off should report ok=false")
	}
	recs, err := p.Records(context.Background())
	if err != nil {
		t.Fatalf("Records: %v", err)
	}
	if len(recs) != 0 {
		t.Errorf("empty roots → %d records, want 0", len(recs))
	}
	res, err := p.Usage(context.Background(), registry.Query{})
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if len(res.Records) != 0 {
		t.Errorf("empty roots Usage → %d records, want 0", len(res.Records))
	}
}
