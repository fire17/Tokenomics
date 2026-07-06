package applyplan

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/snapshot"
)

// actionablePlan builds a Plan that contains real ensure + forbid steps, so the
// NoopExecutor is exercised against work it deliberately declines to do.
func actionablePlan(t *testing.T) PlanResult {
	t.Helper()
	pol := mkPolicy(
		"r",
		tool{id: "needs-install", state: policy.StateRequired}, // absent → ensure
		tool{id: "must-remove", state: policy.StateForbidden},  // present → forbid
	)
	snap := mkSnap(entry{id: "must-remove", present: true})
	p := Plan(pol, snap, fixedNow)
	if p.Actionable == 0 {
		t.Fatalf("fixture is not actionable")
	}
	return p
}

// VAL-RECONCILE-005: NoopExecutor.Apply returns every StepOutcome.Skipped==true
// (reason scripts-deferred) and mutates nothing, even for actionable steps.
func TestNoopExecutor_AllSkipped_NoSideEffects(t *testing.T) {
	p := actionablePlan(t)

	// A canary directory the executor must never touch (proves no side effects).
	canary := filepath.Join(t.TempDir(), "canary")
	if err := os.MkdirAll(canary, 0o755); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadDir(canary)

	res := NoopExecutor{}.Apply(context.Background(), p)

	if len(res.Per) != len(p.Steps) {
		t.Fatalf("got %d outcomes, want %d (one per step)", len(res.Per), len(p.Steps))
	}
	for _, o := range res.Per {
		if !o.Skipped {
			t.Errorf("%s: Skipped=false, want true", o.RecID)
		}
		if o.Failed {
			t.Errorf("%s: Failed=true, want false", o.RecID)
		}
		if o.Reason != SkipReasonScriptsDeferred {
			t.Errorf("%s: Reason=%q, want %q", o.RecID, o.Reason, SkipReasonScriptsDeferred)
		}
	}
	after, _ := os.ReadDir(canary)
	if len(after) != len(before) {
		t.Errorf("NoopExecutor mutated the filesystem: %d → %d entries", len(before), len(after))
	}
}

// VAL-RECONCILE-006: ApplyResult.Mutated() is false for a NoopExecutor result.
func TestNoopExecutor_MutatedFalse(t *testing.T) {
	p := actionablePlan(t)
	res := NoopExecutor{}.Apply(context.Background(), p)
	if res.Mutated() {
		t.Errorf("NoopExecutor result Mutated()=true, want false")
	}
	// And an empty plan is also non-mutating.
	if (ApplyResult{}).Mutated() {
		t.Errorf("empty ApplyResult Mutated()=true, want false")
	}
	// Sanity: a non-skipped outcome DOES flip Mutated (guards against a stub that
	// always returns false).
	mutating := ApplyResult{Per: []StepOutcome{{RecID: "x", Skipped: false}}}
	if !mutating.Mutated() {
		t.Errorf("a non-skipped outcome must make Mutated()==true")
	}
}

// VAL-RECONCILE-007: ScriptExecutor is a DEFER-P5 seam, NOT implemented. The
// package ships only the Executor interface + NoopExecutor. Proven by (a) a
// source scan showing no ScriptExecutor implementation and (b) NoopExecutor being
// the only Executor implementation, wired as the honest default.
func TestScriptExecutor_NotImplemented(t *testing.T) {
	// (a) No ScriptExecutor type/impl in the non-test source.
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "type ScriptExecutor") || strings.Contains(string(b), "func (ScriptExecutor)") || strings.Contains(string(b), "func (e ScriptExecutor)") {
			t.Errorf("%s implements ScriptExecutor — it must remain a DEFER-P5 seam (VAL-RECONCILE-007)", f)
		}
	}
	// (b) NoopExecutor satisfies the interface and is the shipped default.
	var _ Executor = NoopExecutor{}
	if _, ok := DefaultExecutor().(NoopExecutor); !ok {
		t.Errorf("DefaultExecutor() is not NoopExecutor — the honest Phase-1 default")
	}
}

// VAL-RECONCILE-008: a Phase-1 apply (NoopExecutor) invokes engine.Assemble
// exactly once — the second re-detect is skipped because Mutated()==false. Proven
// with a counting AssembleFunc through the Converge primitive.
func TestConverge_SingleAssemble_NoopExecutor(t *testing.T) {
	pol := mkPolicy("r", tool{id: "a", state: policy.StateRequired})
	snap := mkSnap(entry{id: "a", present: false}) // actionable (ensure), but noop-applied

	var calls int
	assemble := func(ctx context.Context) (snapshot.Snapshot, error) {
		calls++
		return snap, nil
	}
	res, err := Converge(context.Background(), pol, assemble, NoopExecutor{}, fixedNow)
	if err != nil {
		t.Fatalf("Converge: %v", err)
	}
	if calls != 1 {
		t.Errorf("assemble called %d times, want 1 (NoopExecutor ⇒ no re-detect)", calls)
	}
	if res.Assembles != 1 {
		t.Errorf("Result.Assembles = %d, want 1", res.Assembles)
	}
	if res.Plan.Actionable != 1 {
		t.Errorf("plan should still be actionable (ensure a); got %d", res.Plan.Actionable)
	}
}

// The conditional re-detect DOES run a second Assemble when the executor mutates
// state — proving the gate is real, not hard-wired to one call.
func TestConverge_ReDetects_WhenMutated(t *testing.T) {
	pol := mkPolicy("r", tool{id: "a", state: policy.StateRequired})
	snap := mkSnap(entry{id: "a", present: false})

	var calls int
	assemble := func(ctx context.Context) (snapshot.Snapshot, error) {
		calls++
		return snap, nil
	}
	res, err := Converge(context.Background(), pol, assemble, mutatingExecutor{}, fixedNow)
	if err != nil {
		t.Fatalf("Converge: %v", err)
	}
	if calls != 2 {
		t.Errorf("assemble called %d times, want 2 (mutating executor ⇒ re-detect)", calls)
	}
	if res.Assembles != 2 {
		t.Errorf("Result.Assembles = %d, want 2", res.Assembles)
	}
}

// mutatingExecutor is a TEST-ONLY fake that reports a real state change, so the
// conditional re-detect fires. It is not a ScriptExecutor and installs nothing.
type mutatingExecutor struct{}

func (mutatingExecutor) Apply(ctx context.Context, p PlanResult) ApplyResult {
	per := make([]StepOutcome, 0, len(p.Steps))
	for _, s := range p.Steps {
		// A non-skipped outcome signals a mutation.
		per = append(per, StepOutcome{RecID: s.RecID, Skipped: s.Action == ActionNoop})
	}
	return ApplyResult{Per: per}
}
