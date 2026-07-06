package perfbudget

import (
	"path/filepath"
	"runtime"
	"testing"
)

// Phase-3 perf budgets target binaries that do not exist yet (ADR-Q4/C3, P26).
// Each is an honest skip STUB here: `go test -bench` lists it as skipped with
// reason "phase-3", and flipping its Phase to 1 (plus a real body) activates it
// when the binary lands — no speculative harness is built. VAL-TEST-010.

func BenchmarkAgent304Startup(b *testing.B) { b.Skip("phase-3") }
func BenchmarkServerP99(b *testing.B)       { b.Skip("phase-3") }
func BenchmarkSPAFirstPaint(b *testing.B)   { b.Skip("phase-3") }
func BenchmarkFullSync(b *testing.B)        { b.Skip("phase-3") }

// The skip stubs must correspond 1:1 with the Phase-3 rows in bench-budgets.json,
// and none of them may run under `make bench-check` (which measures Phase-1 only).
func TestPhase3Budgets_AreHonestSkipStubs(t *testing.T) {
	reg, err := Load(repoFile(t, "bench-budgets.json"))
	if err != nil {
		t.Fatal(err)
	}
	p3 := reg.Phase3()
	if len(p3) == 0 {
		t.Fatal("expected Phase-3 budgets in the registry")
	}
	wantNames := map[string]bool{
		"agent_304_startup": true,
		"server_p99":        true,
		"spa_first_paint":   true,
		"full_sync":         true,
	}
	for _, b := range p3 {
		if !wantNames[b.Name] {
			t.Errorf("unexpected Phase-3 budget %q", b.Name)
		}
		if b.Phase != 3 {
			t.Errorf("%s Phase = %d, want 3", b.Name, b.Phase)
		}
	}
	if len(p3) != len(wantNames) {
		t.Errorf("Phase-3 count = %d, want %d (one skip stub per budget)", len(p3), len(wantNames))
	}
	// Phase-1 measurement set must NOT include any Phase-3 budget.
	for _, b := range reg.Phase1() {
		if wantNames[b.Name] {
			t.Errorf("Phase-3 budget %q leaked into the Phase-1 measured set", b.Name)
		}
	}
}

// repoFile resolves a path relative to the repo root from this test's location
// (internal/core/testutil/perfbudget → up 4).
func repoFile(t *testing.T, rel string) string {
	t.Helper()
	_, self, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Join(filepath.Dir(self), "..", "..", "..", "..")
	return filepath.Join(root, rel)
}
