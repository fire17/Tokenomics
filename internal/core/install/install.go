package install

import (
	"fmt"
	"regexp"
	"strings"

	"tokenomics/internal/core/detect"
)

// StepKind classifies one install step. The kind drives both the consent class
// (an "install" step that writes a harness path is the risky one) and the UI
// grouping of a plan.
type StepKind string

// The step kinds a spec may declare, in the order a plan runs them.
const (
	KindPreflight StepKind = "preflight" // read-only probe (is the dep here? is it already installed?)
	KindDep       StepKind = "dep"       // install a prerequisite (package manager, runtime)
	KindInstall   StepKind = "install"   // fetch/place the tool itself
	KindConfigure StepKind = "configure" // wire it into a harness (skill dir, mcpServers, statusLine)
	KindActivate  StepKind = "activate"  // switch it on (enable flag, register hook)
	KindVerify    StepKind = "verify"    // prove it is live (beyond the activation signatures)
)

var stepKinds = map[StepKind]bool{
	KindPreflight: true, KindDep: true, KindInstall: true,
	KindConfigure: true, KindActivate: true, KindVerify: true,
}

// EffectScope names WHERE a step writes — the blast-radius vocabulary. It is the
// field the safety gate keys off: every ScopeHarness effect is surfaced up front
// in Plan.HarnessWrites, so a plan can never touch a harness file the operator
// did not see listed.
type EffectScope string

// The scopes a step's write can land in. The harness scope is the consent-gated one
// (hard rule 2): a dry-run plan projects those writes and never performs them.
const (
	ScopeNone       EffectScope = "none"        // nothing written (a probe)
	ScopeToolConfig EffectScope = "tool-config" // under safeio.ConfigPath — always allowed (hard rule 2)
	ScopeHarness    EffectScope = "harness"     // ~/.claude, ~/.codex — CONSENT-GATED, never written in dry-run
	ScopeSystem     EffectScope = "system"      // PATH, brew, cargo, uv caches — outside both
)

var effectScopes = map[EffectScope]bool{
	ScopeNone: true, ScopeToolConfig: true, ScopeHarness: true, ScopeSystem: true,
}

// EffectOp is what a step does to a path.
type EffectOp string

// What a step does to a path. Only OpRead is guaranteed side-effect-free.
const (
	OpRead   EffectOp = "read"
	OpCreate EffectOp = "create"
	OpModify EffectOp = "modify"
)

var effectOps = map[EffectOp]bool{OpRead: true, OpCreate: true, OpModify: true}

// Effect is one declared filesystem consequence of a step, stated BEFORE
// anything runs. Path is display-form and home-relative ("~/.claude/skills/x")
// so a plan is host-independent and byte-deterministic.
type Effect struct {
	Path  string      `json:"path"`
	Op    EffectOp    `json:"op"`
	Scope EffectScope `json:"scope"`
}

// Requirement is a preflight prerequisite: a binary that must be on PATH before
// the spec can run. Install is the (authored, unverified) hint shown when it is
// missing; it is never executed by this package.
type Requirement struct {
	Binary string `json:"binary"`
	Why    string `json:"why"`
	Hint   string `json:"hint,omitempty"`
}

// Step is one ordered unit of an install. Command is DATA — a /bin/sh line that
// this package never runs.
//
// Idempotent declares that re-running the step after a crash is safe; the
// checkpoint ledger relies on it for resumability. A step that is NOT idempotent
// MUST declare a Rollback (Validate enforces it), because a resumed run may have
// to undo a half-applied step before retrying.
type Step struct {
	ID          string   `json:"id"`
	Kind        StepKind `json:"kind"`
	Description string   `json:"description"`
	Command     string   `json:"command"`
	Effects     []Effect `json:"effects,omitempty"`
	// Idempotent: safe to re-run (the resumability contract).
	Idempotent bool `json:"idempotent"`
	// Rollback undoes this step. Required when !Idempotent. Data only.
	Rollback string `json:"rollback,omitempty"`
	// TimeoutSeconds bounds the step. 0 means the engine default (defaultStepTimeoutSec).
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
}

// defaultStepTimeoutSec mirrors the existing executor's per-step bound
// (cmd/tokenomics/apply_exec.go stepTimeout = 120s) so the two engines cannot
// drift into different DoS envelopes.
const defaultStepTimeoutSec = 120

// InstallSpec is one recommendation's install recipe for one harness. It is pure
// data: catalog-authored today in Go, JSON-loadable later with the same
// forward-tolerance rule as the rec catalog (unknown fields ignored, never
// rejected).
type InstallSpec struct {
	RecID   string `json:"rec_id"`
	Harness string `json:"harness"` // providers vocabulary: "claude" | "codex"
	// Provenance is the honesty badge: "authored" means the commands are written
	// but NOT verified on a real machine (they have never been executed anywhere —
	// dry-run only). "verified" is earned in a sandbox (P2b), never assumed.
	Provenance string `json:"provenance"`
	Summary    string `json:"summary"`

	Requires []Requirement `json:"requires,omitempty"`
	Steps    []Step        `json:"steps"`
	// Activation reuses the detector's presence signatures — the SAME tests
	// `tokenomics recs status` evaluates. No second notion of "installed".
	Activation []detect.Signature `json:"activation"`
	// Rollback is the whole-spec undo, run when a step fails past healing and the
	// per-step Rollbacks are not enough (e.g. restore the backed-up harness files).
	Rollback []Step `json:"rollback,omitempty"`
	Notes    string `json:"notes,omitempty"`
}

// slugRe mirrors registry's id shape so an InstallSpec cannot name a rec the
// catalog could never hold.
var slugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Validate is the cheap gate every spec passes before it can be planned. Rules:
// slug-shaped RecID; non-empty Harness/Provenance/Summary; at least one step;
// unique, slug-shaped step IDs; known kind/op/scope; non-empty Command on every
// non-preflight step; a non-idempotent step MUST carry a Rollback; at least one
// activation signature (a spec with no way to prove it worked is not a spec).
func (s InstallSpec) Validate() error {
	if !slugRe.MatchString(s.RecID) {
		return fmt.Errorf("install: rec id %q must be slug-shaped", s.RecID)
	}
	if s.Harness == "" {
		return fmt.Errorf("install %q: harness is required", s.RecID)
	}
	if s.Provenance != "authored" && s.Provenance != "verified" {
		return fmt.Errorf("install %q: provenance must be authored|verified, got %q", s.RecID, s.Provenance)
	}
	if strings.TrimSpace(s.Summary) == "" {
		return fmt.Errorf("install %q: summary is required", s.RecID)
	}
	if len(s.Steps) == 0 {
		return fmt.Errorf("install %q: at least one step is required", s.RecID)
	}
	if len(s.Activation) == 0 {
		return fmt.Errorf("install %q: at least one activation signature is required", s.RecID)
	}
	seen := make(map[string]bool, len(s.Steps))
	all := make([]Step, 0, len(s.Steps)+len(s.Rollback))
	all = append(all, s.Steps...)
	all = append(all, s.Rollback...)
	for _, st := range all {
		if !slugRe.MatchString(st.ID) {
			return fmt.Errorf("install %q: step id %q must be slug-shaped", s.RecID, st.ID)
		}
		if seen[st.ID] {
			return fmt.Errorf("install %q: duplicate step id %q", s.RecID, st.ID)
		}
		seen[st.ID] = true
		if !stepKinds[st.Kind] {
			return fmt.Errorf("install %q: step %q has unknown kind %q", s.RecID, st.ID, st.Kind)
		}
		if strings.TrimSpace(st.Command) == "" {
			return fmt.Errorf("install %q: step %q has an empty command", s.RecID, st.ID)
		}
		if !st.Idempotent && strings.TrimSpace(st.Rollback) == "" {
			return fmt.Errorf("install %q: step %q is not idempotent and must declare a rollback", s.RecID, st.ID)
		}
		if st.TimeoutSeconds < 0 {
			return fmt.Errorf("install %q: step %q has a negative timeout", s.RecID, st.ID)
		}
		// Merge safety (mergesafety.go): a step writing a SHARED harness container must
		// not truncate it. Serialization cannot rescue a non-merging writer — it would
		// simply destroy the previous rec's entry in an orderly fashion.
		if err := checkMergeSafety(s.RecID, st); err != nil {
			return err
		}
		for _, e := range st.Effects {
			if strings.TrimSpace(e.Path) == "" {
				return fmt.Errorf("install %q: step %q has an effect with no path", s.RecID, st.ID)
			}
			if !effectOps[e.Op] {
				return fmt.Errorf("install %q: step %q effect on %q has unknown op %q", s.RecID, st.ID, e.Path, e.Op)
			}
			if !effectScopes[e.Scope] {
				return fmt.Errorf("install %q: step %q effect on %q has unknown scope %q", s.RecID, st.ID, e.Path, e.Scope)
			}
		}
	}
	for _, r := range s.Requires {
		if strings.TrimSpace(r.Binary) == "" {
			return fmt.Errorf("install %q: requirement with no binary", s.RecID)
		}
	}
	return nil
}

// ActivationChecker answers "is this rec actually live right now?" — the step the
// current apply path never takes. The detector-backed implementation is the only
// one that ships; the interface exists so a sandbox/remote client (P2b/P3b) can
// answer for a machine that is not this one.
type ActivationChecker interface {
	// Active evaluates the spec's activation signatures. matchedBy names the
	// signature kind that fired (empty when inactive).
	Active(spec InstallSpec) (active bool, matchedBy string)
}

// DetectChecker is the local ActivationChecker: it evaluates the spec's
// detect.Signatures against the real machine's detection sources (read-only).
type DetectChecker struct {
	Sources detect.Sources
}

// Active implements ActivationChecker via detect.DetectTool — the exact call the
// rec-status surface makes, so the two can never disagree.
func (c DetectChecker) Active(spec InstallSpec) (bool, string) {
	res := detect.DetectTool(c.Sources, spec.RecID, spec.Activation)
	return res.Present, string(res.MatchedBy)
}

var _ ActivationChecker = DetectChecker{}
