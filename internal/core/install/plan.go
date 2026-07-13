package install

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"tokenomics/internal/core/detect"
)

// PlanVersion is this artifact's contract version. It is INDEPENDENT of
// snapshot.SchemaVersion (which stays "1", untouched by P2a): a plan is a new
// artifact, not a snapshot field.
const PlanVersion = "1"

// PlannedStep is one step as it appears in a plan: the spec's step plus its
// resolved timeout and its stable CheckpointID — the key the (future) resumable
// executor writes into its append-only ledger and skips on replay.
type PlannedStep struct {
	Index          int      `json:"index"`
	ID             string   `json:"id"`
	Kind           StepKind `json:"kind"`
	Description    string   `json:"description"`
	Command        string   `json:"command"`
	Effects        []Effect `json:"effects,omitempty"`
	Idempotent     bool     `json:"idempotent"`
	Rollback       string   `json:"rollback,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds"`
	CheckpointID   string   `json:"checkpoint_id"`
}

// Plan is the typed dry-run artifact: exactly what WOULD run, in order, and what
// it WOULD touch. It is pure data with no clock and no host-absolute paths, so
// it is byte-deterministic (golden-testable, diffable, safe to show as a preview
// and to hash for a consent record).
type Plan struct {
	PlanVersion string `json:"plan_version"`
	RecID       string `json:"rec_id"`
	Harness     string `json:"harness"`
	Provenance  string `json:"provenance"`
	Summary     string `json:"summary"`
	// DryRun is always true in this build: nothing in this package executes.
	DryRun bool `json:"dry_run"`

	Requires   []Requirement      `json:"requires,omitempty"`
	Steps      []PlannedStep      `json:"steps"`
	Activation []detect.Signature `json:"activation"`
	Rollback   []PlannedStep      `json:"rollback,omitempty"`

	// HarnessWrites is the blast radius, stated up front: every ScopeHarness
	// effect the plan declares. Non-empty ⇒ ConsentRequired.
	HarnessWrites []Effect `json:"harness_writes,omitempty"`
	// ConsentRequired reports that executing this plan would write outside the
	// tool's own config dir, which CLAUDE.md hard rule 2 forbids today. See
	// .deify/endgame-mission/P2A-INSTALL-ENGINE.md §4 (owner decision).
	ConsentRequired bool `json:"consent_required"`
	// PlanHash is the content hash of the plan's steps + activation. It is the
	// consent key: a consent recorded against one hash never authorizes a
	// different plan (mirrors applyplan.SetupHash / policy.ToolPolicy.Pin).
	PlanHash string   `json:"plan_hash"`
	Warnings []string `json:"warnings,omitempty"`
	// Collisions are the other recs contending for the surfaces this install touches,
	// injected by a CollisionAdvisor (see advisor.go). Structured alongside the prose
	// warnings so a frontend can render them without parsing text. Empty when no
	// advisor was supplied — honest silence, never a fabricated all-clear.
	Collisions []Advisory `json:"collisions,omitempty"`
}

// BuildPlan turns a spec into its deterministic dry-run plan. It is PURE: no
// exec, no filesystem, no clock, no network. The same spec always yields
// byte-identical JSON.
func BuildPlan(spec InstallSpec) (Plan, error) {
	if err := spec.Validate(); err != nil {
		return Plan{}, err
	}
	p := Plan{
		PlanVersion: PlanVersion,
		RecID:       spec.RecID,
		Harness:     spec.Harness,
		Provenance:  spec.Provenance,
		Summary:     spec.Summary,
		DryRun:      true,
		Requires:    spec.Requires,
		Steps:       planSteps(spec, spec.Steps),
		Rollback:    planSteps(spec, spec.Rollback),
		Activation:  spec.Activation,
	}
	for _, st := range p.Steps {
		for _, e := range st.Effects {
			if e.Scope == ScopeHarness && e.Op != OpRead {
				p.HarnessWrites = append(p.HarnessWrites, e)
			}
		}
	}
	p.ConsentRequired = len(p.HarnessWrites) > 0
	p.Warnings = warnings(spec, p)
	p.PlanHash = hashPlan(p)
	return p, nil
}

// planSteps resolves each step's timeout and derives its checkpoint id.
func planSteps(spec InstallSpec, steps []Step) []PlannedStep {
	if len(steps) == 0 {
		return nil
	}
	out := make([]PlannedStep, 0, len(steps))
	for i, st := range steps {
		to := st.TimeoutSeconds
		if to == 0 {
			to = defaultStepTimeoutSec
		}
		out = append(out, PlannedStep{
			Index:          i + 1,
			ID:             st.ID,
			Kind:           st.Kind,
			Description:    st.Description,
			Command:        st.Command,
			Effects:        st.Effects,
			Idempotent:     st.Idempotent,
			Rollback:       st.Rollback,
			TimeoutSeconds: to,
			CheckpointID:   checkpointID(spec.RecID, spec.Harness, st.ID, st.Command),
		})
	}
	return out
}

// checkpointID is the stable resume key for one step: sha256 over the tuple that
// defines the step's identity AND its content, truncated to 12 hex chars. Editing
// a step's command changes its checkpoint, so a resumed run re-executes it rather
// than silently skipping the new content.
func checkpointID(recID, harness, stepID, command string) string {
	sum := sha256.Sum256([]byte(recID + "\x00" + harness + "\x00" + stepID + "\x00" + command))
	return hex.EncodeToString(sum[:])[:12]
}

// hashPlan is the plan's content hash: every step's checkpoint + effect, plus the
// activation signatures. Deliberately excludes prose (summary/description/
// warnings) so a doc reword does not invalidate an operator's consent, and
// excludes PlanHash itself.
func hashPlan(p Plan) string {
	var b strings.Builder
	b.WriteString(p.PlanVersion + "\x00" + p.RecID + "\x00" + p.Harness + "\n")
	for _, list := range [][]PlannedStep{p.Steps, p.Rollback} {
		for _, st := range list {
			b.WriteString(st.CheckpointID + "\x00" + string(st.Kind) + "\x00" + strconv.Itoa(st.TimeoutSeconds) + "\x00" + st.Rollback + "\n")
			for _, e := range st.Effects {
				b.WriteString("  " + e.Path + "\x00" + string(e.Op) + "\x00" + string(e.Scope) + "\n")
			}
		}
	}
	for _, sig := range p.Activation {
		b.WriteString("@" + string(sig.Kind) + "\x00" + sig.Param + "\n")
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// warnings states the honest caveats a preview must show.
func warnings(spec InstallSpec, p Plan) []string {
	var w []string
	if spec.Provenance == "authored" {
		w = append(w, "commands are AUTHORED and UNVERIFIED — they have never been executed; verify in a sandbox before trusting them")
	}
	if p.ConsentRequired {
		w = append(w, fmt.Sprintf("executing this plan would write %d harness path(s) outside the tool's config dir — blocked by hard rule 2 until the consent mechanism is signed off (see .deify/endgame-mission/P2A-INSTALL-ENGINE.md §4)", len(p.HarnessWrites)))
	}
	w = append(w, "dry-run only: this build has no execute path and writes nothing")
	return w
}

// JSON renders the plan as deterministic, indented JSON (struct-only, no maps —
// so field order is fixed by the type, not by iteration).
func (p Plan) JSON() ([]byte, error) {
	return json.MarshalIndent(p, "", "  ")
}

// ErrNoSpec reports that no install spec is authored for a rec id. It is the
// honest answer for the 17 catalog entries P2a has not yet specced — never a
// fabricated plan.
type ErrNoSpec struct{ RecID string }

func (e ErrNoSpec) Error() string {
	return fmt.Sprintf("install: no install spec authored for rec %q (specced: %s)", e.RecID, strings.Join(SpecIDs(), ", "))
}

// PlanFor builds the dry-run plan for a rec id from the pilot spec set.
func PlanFor(recID string) (Plan, error) {
	spec, ok := SpecFor(recID)
	if !ok {
		return Plan{}, ErrNoSpec{RecID: recID}
	}
	return BuildPlan(spec)
}
