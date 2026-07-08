package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"syscall"
	"time"

	"tokenomics/internal/core/applyplan"
	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/safeio"
	"tokenomics/internal/core/snapshot"
)

// stepTimeout bounds each install/prep/activate script (DESIGN §7 DoS bound). Per
// step, not per run: worst-case wall clock is stepTimeout × script-count.
const stepTimeout = 120 * time.Second

// applyLockName is the per-machine advisory single-flight lock the executor holds
// for the duration of a mutating apply (DESIGN §7/§9): a scheduled apply and a
// manual apply must never run installers concurrently on one box.
const applyLockName = "apply.lock"

// scriptExecutor is the real Phase-2 apply executor (mission-002 GAP-001). It runs
// each ensure step's snapshot.HarnessSetup install/prep/activate scripts, but only
// after the plan's content hash (Step.SetupHash) matches the operator-approved
// ToolPolicy.Pin — an unpinned or mismatched script is REFUSED, never evaluated
// (DESIGN §9 "no eval of unpinned"). A refused or failed step leaves the rec
// non-compliant; the re-detect then drives residual drift (apply exit 4). There is
// no rollback (third-party scripts are non-invertible) and a restart is never
// forced — safety is forward-only idempotent convergence + hash-pinning.
//
// It lives at the command layer, NOT in the applyplan leaf, so applyplan keeps its
// engine/exec/safeio-free import graph (VAL-RECONCILE-004) and DefaultExecutor()
// stays the honest NoopExecutor (VAL-RECONCILE-007). Real execution is explicit
// operator opt-in via `apply --execute`; without it the honest NoopExecutor runs.
type scriptExecutor struct {
	pins     map[string]string // recID → approved SetupHash (from ToolPolicy.Pin)
	failFast bool
	timeout  time.Duration
	now      func() time.Time
}

// newScriptExecutor builds the executor from the resolved policy: it captures each
// tool's Pin as the approved-Setup revision the hash gate enforces.
func newScriptExecutor(pol policy.Policy, failFast bool) *scriptExecutor {
	pins := make(map[string]string, len(pol.Tools))
	for _, tp := range pol.Tools {
		if tp.Pin != "" {
			pins[tp.ID] = tp.Pin
		}
	}
	return &scriptExecutor{pins: pins, failFast: failFast, timeout: stepTimeout, now: time.Now}
}

// Apply runs the plan's ensure steps under the per-machine single-flight lock.
// Forbid/noop steps mutate nothing (removal is out of scope, DESIGN "no rollback").
// A step whose Setup content is unpinned or hash-mismatched is refused. On a
// --fail-fast run the first failing step aborts the batch; the remainder report as
// skipped (not attempted).
func (e *scriptExecutor) Apply(ctx context.Context, p applyplan.PlanResult) applyplan.ApplyResult {
	per := make([]applyplan.StepOutcome, 0, len(p.Steps))

	// Acquire the per-machine single-flight lock before ANY mutation (DESIGN §7/§9):
	// a scheduled and a manual apply must never install concurrently. If the lock is
	// held (or unavailable), refuse every step — nothing is mutated, so the pre-apply
	// snapshot stays honest and residual drift is reported.
	release, held, err := acquireApplyLock()
	if err != nil || !held {
		reason := "apply-already-running"
		if err != nil {
			reason = "lock-unavailable"
		}
		for _, s := range p.Steps {
			per = append(per, applyplan.StepOutcome{RecID: s.RecID, Skipped: true, Reason: reason})
		}
		return applyplan.ApplyResult{Per: per, ExecutedAt: e.now().UTC()}
	}
	defer release()

	for i, s := range p.Steps {
		o := e.applyStep(ctx, s)
		per = append(per, o)
		if o.Failed && e.failFast {
			for _, rem := range p.Steps[i+1:] {
				per = append(per, applyplan.StepOutcome{RecID: rem.RecID, Skipped: true, Reason: "aborted-fail-fast"})
			}
			break
		}
	}
	return applyplan.ApplyResult{Per: per, ExecutedAt: e.now().UTC()}
}

// applyStep converges one step. Only an ensure step with pinned Setup scripts runs;
// everything else is a non-mutating skip. Err strings are short and secret-free
// (never a script body, path, or captured output — VAL-SAFETY-001).
func (e *scriptExecutor) applyStep(ctx context.Context, s applyplan.Step) applyplan.StepOutcome {
	o := applyplan.StepOutcome{RecID: s.RecID}

	switch s.Action {
	case applyplan.ActionEnsure:
		// handled below
	case applyplan.ActionForbid:
		// Removal is non-invertible and out of scope (DESIGN "no rollback"); the
		// report surfaces "forbidden-present (enforcement deferred)" for the rec.
		o.Skipped, o.Reason = true, "forbid-enforcement-deferred"
		return o
	default: // ActionNoop
		o.Skipped, o.Reason = true, "compliant"
		return o
	}

	if len(s.Setup) == 0 {
		// An ensure with no Setup scripts (the shipped catalog ships none): nothing to
		// run. Skipped, not failed — re-detection still governs compliance.
		o.Skipped, o.Reason = true, "no-setup"
		return o
	}

	// Hash-pin gate (DESIGN §9): refuse any Setup whose plan-computed content hash is
	// unpinned or does not match the operator-approved ToolPolicy.Pin. No eval of an
	// unpinned script. Step.SetupHash is the sha256 the pure Plan derived from the
	// catalog's Setup, so a mismatch means the scripts drifted from what was approved.
	want := e.pins[s.RecID]
	if want == "" || s.SetupHash != want {
		o.Failed, o.Reason, o.Err = true, "pin-mismatch", "setup-not-approved (content hash != policy pin)"
		return o
	}

	if err := e.runSetup(ctx, s.Setup); err != nil {
		o.Failed, o.Reason, o.Err = true, "setup-failed", err.Error()
		return o
	}

	// Installed. A non-skipped outcome flips ApplyResult.Mutated(), so the caller
	// re-detects for honest post-apply compliance (a restart is never forced).
	o.Reason = "installed"
	return o
}

// runSetup runs the install→prep→activate scripts for every harness in the Setup
// map, harness keys sorted for deterministic order. Any script failing stops the
// step (the rec stays non-compliant). It returns a secret-free error.
func (e *scriptExecutor) runSetup(ctx context.Context, setup map[string]snapshot.HarnessSetup) error {
	harnesses := make([]string, 0, len(setup))
	for h := range setup {
		harnesses = append(harnesses, h)
	}
	sort.Strings(harnesses)
	for _, h := range harnesses {
		hs := setup[h]
		for _, script := range []string{hs.Install, hs.Prep, hs.Activate} {
			if script == "" {
				continue
			}
			if err := e.runScript(ctx, script); err != nil {
				return err
			}
		}
	}
	return nil
}

// runScript runs one Setup script via /bin/sh with a per-step timeout at the
// caller's privilege (no escalation). Output is captured only to keep it OFF the
// tool's stdout/stderr; it is deliberately discarded and NEVER surfaced, so no
// script-emitted secret can leak into a report (VAL-SAFETY-001).
func (e *scriptExecutor) runScript(ctx context.Context, script string) error {
	cctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "/bin/sh", "-c", script)
	var sink bytes.Buffer
	cmd.Stdout, cmd.Stderr = &sink, &sink
	err := cmd.Run()
	if cctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("timeout")
	}
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return fmt.Errorf("exit status %d", ee.ExitCode())
		}
		return fmt.Errorf("exec error")
	}
	return nil
}

// acquireApplyLock takes the per-machine advisory apply lock (flock, non-blocking)
// on a 0600 lockfile inside the tool's config dir (the only file the executor
// itself writes — VAL-SAFETY-001). held is false (with a nil error) when another
// apply already holds it; err is non-nil only on a real I/O failure. The returned
// release closure unlocks and closes the file.
func acquireApplyLock() (release func(), held bool, err error) {
	if _, err := safeio.EnsureConfigDir(); err != nil {
		return nil, false, err
	}
	path, err := safeio.ConfigPath(applyLockName)
	if err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close() // EWOULDBLOCK ⇒ another apply holds the lock.
		return nil, false, nil
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, true, nil
}

// Ensure scriptExecutor satisfies the Executor seam at compile time.
var _ applyplan.Executor = (*scriptExecutor)(nil)
