package applyplan_test

// This external test package exercises the reconcile engine through a REAL
// engine.Assemble (injected via the AssembleFunc seam) to prove the apply-path
// budgets. Importing engine HERE does not violate VAL-RECONCILE-004: that
// contract governs the applyplan package's own (non-test) imports, which
// arch_test.go pins. `go list -deps ./internal/core/applyplan` (no -test) stays
// engine-free.

import (
	"context"
	"runtime"
	"sort"
	"testing"
	"time"

	"tokenomics/internal/core/applyplan"
	"tokenomics/internal/core/detect"
	"tokenomics/internal/core/engine"
	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/snapshot"
)

// emptyProvider is a hermetic usage source: no records, always available, no I/O.
type emptyProvider struct{}

func (emptyProvider) ID() string                     { return "empty" }
func (emptyProvider) DisplayName() string            { return "empty" }
func (emptyProvider) Available(context.Context) bool { return true }
func (emptyProvider) Usage(context.Context, registry.Query) (registry.UsageResult, error) {
	return registry.UsageResult{}, nil
}

// absentSources returns detect.Sources that find nothing on the machine, so
// Assemble does no real filesystem/exec/keychain I/O and is fast + deterministic.
func absentSources(home string) *detect.Sources {
	return &detect.Sources{
		Home:         home,
		LookPath:     func(string) (string, bool) { return "", false },
		Run:          func(context.Context, string, ...string) (string, error) { return "", nil },
		FileExists:   func(string) bool { return false },
		ReadFile:     func(string) ([]byte, error) { return nil, context.Canceled },
		Getenv:       func(string) string { return "" },
		Keychain:     func(string) (bool, error) { return false, nil },
		Account:      func() (detect.Account, bool) { return detect.Account{}, false },
		CodexRollout: func() (detect.CodexRollout, bool) { return detect.CodexRollout{}, false },
	}
}

func hermeticAssemble(t testing.TB) applyplan.AssembleFunc {
	t.Helper()
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	opts := engine.Options{
		ToolVersion:   "test",
		Now:           time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC),
		Provider:      emptyProvider{},
		DetectSources: absentSources(home),
	}
	return func(ctx context.Context) (snapshot.Snapshot, error) {
		return engine.Assemble(ctx, opts)
	}
}

// VAL-RECONCILE-009: cold single-shot apply with the Phase-1 NoopExecutor
// completes at p50 < 350ms (a single Assemble). Measured over N runs through the
// Converge primitive with an injected real engine.Assemble.
func TestConverge_ColdApply_P50_Under350ms(t *testing.T) {
	if testing.Short() {
		t.Skip("latency budget skipped in -short")
	}
	assemble := hermeticAssemble(t)
	pol := policy.Policy{Version: 2, Rev: "r", Tools: []policy.ToolPolicy{
		{ID: "auto-compaction", State: policy.StateRequired},
	}}
	ctx := context.Background()

	// Warm up (primes embedded config/catalog parsing).
	if _, err := applyplan.Converge(ctx, pol, assemble, applyplan.NoopExecutor{}, time.Now()); err != nil {
		t.Fatalf("warmup Converge: %v", err)
	}

	const samples = 60
	durs := make([]time.Duration, 0, samples)
	for i := 0; i < samples; i++ {
		start := time.Now()
		res, err := applyplan.Converge(ctx, pol, assemble, applyplan.NoopExecutor{}, time.Now())
		d := time.Since(start)
		if err != nil {
			t.Fatalf("Converge: %v", err)
		}
		if res.Assembles != 1 {
			t.Fatalf("Assembles = %d, want 1 (single-shot NoopExecutor)", res.Assembles)
		}
		durs = append(durs, d)
	}
	sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
	p50 := durs[len(durs)/2]
	if p50 >= 350*time.Millisecond {
		t.Errorf("cold apply p50 = %v, want < 350ms", p50)
	}
	t.Logf("cold apply p50 = %v (n=%d), single Assemble", p50, samples)
}

// VAL-RECONCILE-013: apply is single-shot with no resident daemon — a Converge
// run leaves zero net goroutines and forks no background process.
func TestConverge_NoGoroutineLeak_NoDaemon(t *testing.T) {
	assemble := hermeticAssemble(t)
	pol := policy.Policy{Version: 2, Rev: "r", Tools: []policy.ToolPolicy{
		{ID: "auto-compaction", State: policy.StateRequired},
	}}
	ctx := context.Background()

	// Warm up lazy runtime goroutines before the baseline.
	if _, err := applyplan.Converge(ctx, pol, assemble, applyplan.NoopExecutor{}, time.Now()); err != nil {
		t.Fatalf("warmup: %v", err)
	}
	runtime.GC()
	time.Sleep(50 * time.Millisecond)
	g0 := runtime.NumGoroutine()

	for i := 0; i < 10; i++ {
		if _, err := applyplan.Converge(ctx, pol, assemble, applyplan.NoopExecutor{}, time.Now()); err != nil {
			t.Fatalf("Converge: %v", err)
		}
	}

	// Settle-and-retry: any lazy goroutine winds down asynchronously.
	deadline := time.Now().Add(2 * time.Second)
	g1 := runtime.NumGoroutine()
	for g1 > g0 && time.Now().Before(deadline) {
		runtime.GC()
		time.Sleep(50 * time.Millisecond)
		g1 = runtime.NumGoroutine()
	}
	if g1 > g0 {
		t.Errorf("goroutine leak: net delta %d (%d → %d) — apply must leave no resident daemon", g1-g0, g0, g1)
	}
}
