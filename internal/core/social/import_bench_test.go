package social

import (
	"fmt"
	"testing"
	"time"

	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/usercatalog"
)

// makeImportRecs builds n valid, normalized authored recs with the given id
// prefix — the representative fixture for the import latency budgets.
func makeImportRecs(n int, prefix string) []registry.Recommendation {
	recs := make([]registry.Recommendation, n)
	for i := 0; i < n; i++ {
		r := validRec(fmt.Sprintf("%s-%d", prefix, i))
		r.NormalizeAuthored()
		recs[i] = r
	}
	return recs
}

// minDuration runs f iter times and returns the fastest observation — the floor
// that best reflects the true cost, robust to load spikes on a shared box
// (project memory: perf tests flake under parallel-agent load).
func minDuration(iter int, f func()) time.Duration {
	best := time.Duration(1) << 62
	for i := 0; i < iter; i++ {
		t0 := time.Now()
		f()
		if d := time.Since(t0); d < best {
			best = d
		}
	}
	return best
}

// TestImportLatencyBudgets pins the DESIGN §9 numeric floors (VAL-IMPORT-021):
// classify+diff for N vs M authored recs (N,M ≤ 50) < 10 ms, a full 50-rec
// config Plan+Apply+Save < 50 ms, the atomic Save < 10 ms, per-rec Validate
// < 100 µs, and per-rec sha256 < 50 µs. Skipped under -race (timings inflated).
func TestImportLatencyBudgets(t *testing.T) {
	if importRaceEnabled {
		t.Skip("import latency budgets are asserted without -race instrumentation (VAL-IMPORT-021)")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // real usercatalog.Save target

	const N = 50
	mine := makeImportRecs(N, "mine")
	store := usercatalog.Store{Recommendations: mine}

	// Incoming 50 recs colliding with the store but with changed fields — the
	// heaviest classify path (CollisionMine → diffRecs for every item).
	incoming := makeImportRecs(N, "mine")
	for i := range incoming {
		incoming[i].Title = incoming[i].Title + " (theirs)"
		incoming[i].EffectiveMultiplier = 3.0
	}
	set := ShareSet{Recs: incoming}
	cfg := DefaultConfig()

	// 1) classify + diff (50 vs 50) < 10 ms.
	if d := minDuration(20, func() { _ = BuildPlan(set, nil, store, cfg) }); d > 10*time.Millisecond {
		t.Errorf("classify+diff 50x50 took %v, budget 10ms", d)
	}

	// 2) full 50-rec config Plan+Apply+Save < 50 ms (fresh New recs into an empty
	// store, real atomic Save).
	fresh := ShareSet{Recs: makeImportRecs(N, "fresh")}
	if d := minDuration(10, func() {
		plan := BuildPlan(fresh, nil, usercatalog.Store{}, cfg)
		if _, err := Apply(plan, usercatalog.Store{}, Selection{All: true}, Provenance{FromDevID: "dev"}, usercatalog.Save); err != nil {
			t.Fatal(err)
		}
	}); d > 50*time.Millisecond {
		t.Errorf("Plan+Apply+Save 50 recs took %v, budget 50ms", d)
	}

	// 3) atomic Save of a 50-rec store < 10 ms.
	full := usercatalog.Store{Recommendations: makeImportRecs(N, "save")}
	if d := minDuration(20, func() {
		if _, err := usercatalog.Save(full); err != nil {
			t.Fatal(err)
		}
	}); d > 10*time.Millisecond {
		t.Errorf("atomic Save 50 recs took %v, budget 10ms", d)
	}

	// 4) per-rec Validate < 100 µs.
	one := mine[0]
	if d := minDuration(200, func() { _ = one.Validate() }); d > 100*time.Microsecond {
		t.Errorf("per-rec Validate took %v, budget 100µs", d)
	}

	// 5) per-rec sha256 (the identity used for the converging-no-op check) < 50 µs.
	if d := minDuration(200, func() { _ = recHash(one) }); d > 50*time.Microsecond {
		t.Errorf("per-rec sha256 took %v, budget 50µs", d)
	}
}

// BenchmarkBuildPlan50 measures classify+diff for 50 colliding recs.
func BenchmarkBuildPlan50(b *testing.B) {
	store := usercatalog.Store{Recommendations: makeImportRecs(50, "mine")}
	incoming := makeImportRecs(50, "mine")
	for i := range incoming {
		incoming[i].Title += " (theirs)"
	}
	set := ShareSet{Recs: incoming}
	cfg := DefaultConfig()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = BuildPlan(set, nil, store, cfg)
	}
}

// BenchmarkApplySave50 measures Plan+Apply+Save of 50 fresh recs.
func BenchmarkApplySave50(b *testing.B) {
	b.Setenv("XDG_CONFIG_HOME", b.TempDir())
	set := ShareSet{Recs: makeImportRecs(50, "fresh")}
	cfg := DefaultConfig()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		plan := BuildPlan(set, nil, usercatalog.Store{}, cfg)
		if _, err := Apply(plan, usercatalog.Store{}, Selection{All: true}, Provenance{FromDevID: "dev"}, usercatalog.Save); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkRecHash measures the per-rec sha256 identity.
func BenchmarkRecHash(b *testing.B) {
	r := makeImportRecs(1, "h")[0]
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = recHash(r)
	}
}
