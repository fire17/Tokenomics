package applyplan

import (
	"context"
	"time"

	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/snapshot"
)

// SkipReasonScriptsDeferred is the reason NoopExecutor records for every step:
// real Setup-script execution is a DEFER-P5 Phase-2 seam (AGENTS.md hard rule #3
// — reporting only this phase), so the honest Phase-1 executor changes nothing.
const SkipReasonScriptsDeferred = "scripts-deferred"

// StepOutcome is one step's execution result. Skipped means the executor did not
// touch machine state for this rec (the NoopExecutor sets it for every step);
// Failed means a real executor attempted the step and it errored; PendingRestart
// means the rec was installed but is not yet effective (awaiting a harness
// restart) and so is not-yet-compliant. Reason/Err are short and secret-free
// (never a raw command line, path, or credential). StepOutcome is internal to an
// ApplyResult; it is not part of the serialized report (per_rec uses the
// policy.RecOutcome owner shape).
type StepOutcome struct {
	RecID          string
	Skipped        bool
	Failed         bool
	PendingRestart bool
	Reason         string
	Err            string
}

// ApplyResult is the outcome of applying a Plan. ExecutedAt stamps when the
// executor ran. Mutated() gates the caller's conditional re-detect.
type ApplyResult struct {
	Per        []StepOutcome
	ExecutedAt time.Time
}

// Mutated reports whether the executor actually changed machine state — true iff
// at least one step was NOT skipped (VAL-RECONCILE-006). It gates the caller's
// conditional re-detect: when false (the NoopExecutor always is), the pre-apply
// snapshot is still accurate and the second engine.Assemble is skipped
// (VAL-RECONCILE-008). A real Phase-2 executor that installs something leaves a
// non-skipped outcome, forcing an honest re-detect.
func (r ApplyResult) Mutated() bool {
	for _, o := range r.Per {
		if !o.Skipped {
			return true
		}
	}
	return false
}

// Executor applies a Plan and reports per-step outcomes. It is the Phase-2 seam:
// the only implementation that ships in v1 is NoopExecutor. The real
// ScriptExecutor (running snapshot.HarnessSetup hash-pinned to ToolPolicy.Pin,
// 120s/step, flock single-flight) is a DEFER-P5 seam documented in INTERFACES §6
// and is NOT implemented here (VAL-RECONCILE-007).
type Executor interface {
	Apply(ctx context.Context, p PlanResult) ApplyResult
}

// NoopExecutor is the honest Phase-1 Executor: it executes nothing and reports
// every step Skipped (reason scripts-deferred), even for a Plan full of
// actionable ensure/forbid steps (VAL-RECONCILE-005). It mutates no machine state,
// so ApplyResult.Mutated() is always false for its result (VAL-RECONCILE-006).
type NoopExecutor struct{}

// Apply reports every step as skipped and touches nothing. ctx is accepted for
// interface conformance (a real executor honors cancellation); the noop path has
// nothing to cancel.
func (NoopExecutor) Apply(ctx context.Context, p PlanResult) ApplyResult {
	_ = ctx
	per := make([]StepOutcome, 0, len(p.Steps))
	for _, s := range p.Steps {
		per = append(per, StepOutcome{
			RecID:   s.RecID,
			Skipped: true,
			Reason:  SkipReasonScriptsDeferred,
		})
	}
	return ApplyResult{Per: per, ExecutedAt: time.Now().UTC()}
}

// Ensure NoopExecutor satisfies Executor at compile time.
var _ Executor = NoopExecutor{}

// DefaultExecutor returns the honest Phase-1 default Executor (NoopExecutor). The
// `apply` CLI wiring (W-HL-APPLY) constructs its executor from here, so the
// DEFER-P5 seam ships with a real, non-mutating default rather than a nil or a
// half-built ScriptExecutor (VAL-RECONCILE-007).
func DefaultExecutor() Executor { return NoopExecutor{} }

// AssembleFunc re-detects the machine snapshot. The caller injects an
// engine.Assemble wrapper here so applyplan stays engine-free (VAL-RECONCILE-004);
// tests inject a counting fake to prove the single-Assemble invariant.
type AssembleFunc func(ctx context.Context) (snapshot.Snapshot, error)

// Result is one single-shot reconcile pass: the diff, the apply outcome, the
// FINAL snapshot (the re-detected one when the executor mutated state, else the
// pre-apply one), and how many times Assemble ran (1 with the NoopExecutor).
type Result struct {
	Plan      PlanResult
	Apply     ApplyResult
	Snapshot  snapshot.Snapshot
	Assembles int
}

// Converge runs one single-shot, idempotent reconcile pass and returns without
// leaving any resident daemon or background goroutine (VAL-RECONCILE-013): it
// assembles the snapshot once, plans, applies, and re-detects ONLY when the
// executor reports it mutated state (VAL-RECONCILE-008). With the Phase-1
// NoopExecutor every step is Skipped ⇒ Mutated()==false ⇒ a single Assemble total,
// so the p50 budget of one Assemble holds (VAL-RECONCILE-009). It is the reusable
// core primitive the `apply` CLI (W-HL-APPLY) drives — the conditional re-detect
// lives here, not in the command, so every surface converges identically.
func Converge(ctx context.Context, pol policy.Policy, assemble AssembleFunc, exec Executor, now time.Time) (Result, error) {
	snap, err := assemble(ctx)
	if err != nil {
		return Result{}, err
	}
	plan := Plan(pol, snap, now)
	res := exec.Apply(ctx, plan)
	assembles := 1
	if res.Mutated() {
		// The executor changed machine state, so the pre-apply snapshot is stale:
		// re-detect to report honest post-apply presence.
		snap2, err := assemble(ctx)
		if err != nil {
			return Result{}, err
		}
		snap = snap2
		assembles++
	}
	return Result{Plan: plan, Apply: res, Snapshot: snap, Assembles: assembles}, nil
}
