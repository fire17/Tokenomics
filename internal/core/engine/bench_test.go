package engine

import (
	"context"
	"os"
	"sort"
	"testing"
	"time"
)

// benchAssembleOptions builds a realistic-but-deterministic Assemble workload: a
// fixed clock, absent detection (stub sources), and an injected multi-record
// Claude usage set (scaled up so windows/savings/rating/daily-series all do real
// work). No real machine I/O, so the measurement is the engine's own assembly
// cost and is stable across environments.
func benchAssembleOptions(t interface{ Helper() }) Options {
	t.Helper()
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	return Options{
		ToolVersion:   "bench",
		Now:           now,
		Provider:      stubUsageProvider{recs: claudeUsage(now, 50)},
		DetectSources: stubDetectSources(),
	}
}

// BenchmarkAssemble measures the cost of assembling one snapshot. Evidence for the
// engine.Assemble performance floor (≤500ms typical, p99 ≤1.5s); with injected
// sources this is orders of magnitude under budget.
func BenchmarkAssemble(b *testing.B) {
	b.Setenv("XDG_CONFIG_HOME", b.TempDir())
	opts := benchAssembleOptions(b)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Assemble(ctx, opts); err != nil {
			b.Fatalf("Assemble: %v", err)
		}
	}
}

// TestAssembleLatencyBudget asserts the contract's latency floor directly: over a
// sample of assemblies the MEDIAN (typical) is ≤500ms and the p99 is ≤1.5s. The
// bounds are generous relative to the sub-millisecond stub-provider cost, so the
// test holds even under heavy parallel-agent machine load.
func TestAssembleLatencyBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("latency budget check skipped in -short")
	}
	if os.Getenv("GITHUB_ACTIONS") != "" {
		t.Skip("wall-clock latency budget flakes on shared CI runners; enforced locally + pre-push (make ci)")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	opts := benchAssembleOptions(t)
	ctx := context.Background()

	// Warm up (first call primes embedded config/catalog parsing).
	if _, err := Assemble(ctx, opts); err != nil {
		t.Fatalf("Assemble warmup: %v", err)
	}

	const samples = 200
	durs := make([]time.Duration, 0, samples)
	for i := 0; i < samples; i++ {
		start := time.Now()
		if _, err := Assemble(ctx, opts); err != nil {
			t.Fatalf("Assemble[%d]: %v", i, err)
		}
		durs = append(durs, time.Since(start))
	}
	sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })

	median := durs[len(durs)/2]
	p95 := durs[(len(durs)*95)/100]
	p99 := durs[(len(durs)*99)/100]
	t.Logf("Assemble latency over %d samples: median=%v p95=%v p99=%v max=%v",
		samples, median, p95, p99, durs[len(durs)-1])

	const typicalBudget = 500 * time.Millisecond
	const p99Budget = 1500 * time.Millisecond
	if median > typicalBudget {
		t.Errorf("typical (median) Assemble latency %v exceeds %v budget", median, typicalBudget)
	}
	if p99 > p99Budget {
		t.Errorf("p99 Assemble latency %v exceeds %v budget", p99, p99Budget)
	}
}
