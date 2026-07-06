package providers

import (
	"context"
	"testing"

	"tokenomics/internal/core/registry"
)

func TestDefaultHarnessesRegistered(t *testing.T) {
	r := DefaultHarnesses()
	for _, id := range []string{"claude", "codex"} {
		if _, ok := r.Get(id); !ok {
			t.Errorf("harness %q not registered", id)
		}
	}
	if r.Len() != 2 {
		t.Errorf("harness count = %d, want 2", r.Len())
	}
	// Stubs must not panic and degrade to absent.
	for _, p := range r.List() {
		got, err := p.Detect(context.Background())
		if err != nil {
			t.Errorf("%s Detect error: %v", p.ID(), err)
		}
		if got.Present {
			t.Errorf("%s stub reported Present=true", p.ID())
		}
	}
}

func TestDefaultDataProvidersRegistered(t *testing.T) {
	r := DefaultData()
	for _, id := range []string{"native", "ccusage"} {
		if _, ok := r.Get(id); !ok {
			t.Errorf("data provider %q not registered", id)
		}
	}
	native, _ := r.Get("native")
	if !native.Available(context.Background()) {
		t.Error("native provider should always be available")
	}
	// The default ccusage provider probes for a directly-installed `ccusage`
	// binary; none is on PATH here, so it is a graceful no-op and native serves
	// data. (The npx live path and mapping are covered in the data package.)
	ccusage, _ := r.Get("ccusage")
	if ccusage.Available(context.Background()) {
		t.Error("ccusage should report unavailable when no direct binary is installed")
	}
}

func TestDefaultCatalogOrderedAndComplete(t *testing.T) {
	r := DefaultCatalog()
	list := r.List()
	if len(list) < 10 {
		t.Fatalf("catalog has %d entries, want the full seed set", len(list))
	}
	// The three real biggest-savings-first method entries lead; the mock spotlight
	// (0shot-distilation) now sits at the BOTTOM of the Methods section (Rank 4).
	if list[0].ID != "plan-arbitrage" || list[1].ID != "codex-utilization" ||
		list[2].ID != "auto-compaction" || list[3].ID != "0shot-distilation" {
		t.Errorf("menu order = %s,%s,%s,%s; want plan-arbitrage,codex-utilization,auto-compaction,0shot-distilation",
			list[0].ID, list[1].ID, list[2].ID, list[3].ID)
	}
	// Every entry carries multipliers + action options (the seam).
	for _, rec := range list {
		if rec.TokenMultiplier <= 0 || rec.CostMultiplier <= 0 {
			t.Errorf("%s missing multipliers: token=%v cost=%v", rec.ID, rec.TokenMultiplier, rec.CostMultiplier)
		}
		if len(rec.ActionOptions) == 0 {
			t.Errorf("%s has no action options", rec.ID)
		}
	}
}

// VAL-ARCH-004: a new entry appears by registering data/an implementation —
// without editing existing entries.
func TestOpenClosed_NewEntriesWithoutEditingExisting(t *testing.T) {
	// Harness: add a third harness; the existing two are untouched.
	hr := DefaultHarnesses()
	before := hr.Len()
	claudeBefore, _ := hr.Get("claude")
	if err := hr.Register(newHarnessStub{}); err != nil {
		t.Fatalf("registering new harness: %v", err)
	}
	if hr.Len() != before+1 {
		t.Errorf("harness count = %d, want %d", hr.Len(), before+1)
	}
	if _, ok := hr.Get("opencode"); !ok {
		t.Error("new harness not visible after registration")
	}
	if claudeAfter, _ := hr.Get("claude"); claudeAfter.ID() != claudeBefore.ID() {
		t.Error("existing harness changed after adding a new one")
	}
	// Duplicate registration is rejected (no silent shadowing).
	if err := hr.Register(claudeHarness{}); err == nil {
		t.Error("expected duplicate harness registration to error")
	}

	// Data provider: add a new source.
	dr := DefaultData()
	dBefore := dr.Len()
	if err := dr.Register(newDataStub{}); err != nil {
		t.Fatalf("registering new data provider: %v", err)
	}
	if _, ok := dr.Get("mock-source"); !ok || dr.Len() != dBefore+1 {
		t.Error("new data provider not visible after registration")
	}

	// Catalog: add a new recommendation; ordering and existing entries hold.
	cr := DefaultCatalog()
	cBefore := cr.Len()
	if err := cr.Register(registry.Recommendation{
		ID: "my-new-tool", Title: "My New Tool", Category: "skill", Rank: 17,
		TokenMultiplier: 1.4, CostMultiplier: 0.8, ActionOptions: []string{"View details"},
	}); err != nil {
		t.Fatalf("registering new recommendation: %v", err)
	}
	if cr.Len() != cBefore+1 {
		t.Errorf("catalog count = %d, want %d", cr.Len(), cBefore+1)
	}
	if _, ok := cr.Get("my-new-tool"); !ok {
		t.Error("new recommendation not visible after registration")
	}
	if _, ok := cr.Get("plan-arbitrage"); !ok {
		t.Error("existing recommendation lost after adding a new one")
	}
}

type newHarnessStub struct{}

func (newHarnessStub) ID() string          { return "opencode" }
func (newHarnessStub) DisplayName() string { return "OpenCode" }
func (newHarnessStub) Detect(ctx context.Context) (registry.HarnessDetection, error) {
	return registry.HarnessDetection{}, nil
}

type newDataStub struct{}

func (newDataStub) ID() string                         { return "mock-source" }
func (newDataStub) DisplayName() string                { return "Mock Source" }
func (newDataStub) Available(ctx context.Context) bool { return true }
func (newDataStub) Usage(ctx context.Context, q registry.Query) (registry.UsageResult, error) {
	return registry.UsageResult{}, nil
}
