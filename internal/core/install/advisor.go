package install

import (
	"fmt"
	"sort"
)

// ---------------------------------------------------------------------------
// Collision advisory seam (board #19).
//
// A plan must say what ELSE contends for the surfaces it touches: two recs that
// both rewrite ~/.claude.json#mcpServers coexist fine when installed SEQUENTIALLY,
// but a concurrent read-modify-write drops one. The analysis lives in
// internal/core/collide — which IMPORTS this package (it reads InstallSpec.Effects
// as declared surfaces). So install cannot import collide: that is a cycle.
//
// Dependency inversion, same shape as ledger's Fingerprinter: install DECLARES the
// interface, and the command layer — the one place allowed to know about both —
// injects the collide-backed implementation.
//
// ADVISORY, NOT A GATE (owner ruling): a needs-ordering verdict is a serialization
// requirement, not an incompatibility. The local case is already serialized by the
// executor's per-machine flock (cmd/tokenomics/apply_exec.go); the real exposure is
// fleet/remote installs (P3b). Refusal semantics ride with the §4 execute decision
// and are deliberately not built.
// ---------------------------------------------------------------------------

// Verdict classifies one contended pair. It mirrors collide's vocabulary without
// importing it (the string values are the contract between the two).
type Verdict string

// The two verdicts worth telling an operator about. NeedsOrdering is a serialization
// requirement (install them one after the other), not a refusal; Incompatible is the
// catalog's authored ground truth that the two recs must not both be installed.
const (
	VerdictNeedsOrdering Verdict = "needs-ordering"
	VerdictIncompatible  Verdict = "incompatible"
)

// Advisory is one other rec that contends with the planned one, and why.
// Present reports whether that other rec is installed on THIS machine right now —
// a contended pair where the other half is already here is the live case; one where
// it is not is a caution for later.
type Advisory struct {
	Other   string  `json:"other"`
	Verdict Verdict `json:"verdict"`
	Reason  string  `json:"reason"`
	Present bool    `json:"present"`
}

// CollisionAdvisor answers "what else contends with this rec's install?". A nil
// advisor means no collision knowledge — the plan is still produced, with no
// collision warnings (honest silence, never a fabricated all-clear).
type CollisionAdvisor interface {
	Advise(recID string) []Advisory
}

// Advise appends the advisor's findings to the plan as warnings, in a deterministic
// order (live/Present pairs first — they are the ones that can bite today — then by
// verdict severity, then by rec id).
//
// The warnings are PROSE and are deliberately NOT part of PlanHash (which binds
// commands + effects + activation only), so a new catalog rec appearing beside this
// one can never silently revoke an operator's recorded consent. BuildPlan stays pure;
// this is the one place a plan learns about the world outside its own spec.
func (p *Plan) Advise(a CollisionAdvisor) {
	if a == nil {
		return
	}
	adv := append([]Advisory(nil), a.Advise(p.RecID)...)
	sort.SliceStable(adv, func(i, j int) bool {
		if adv[i].Present != adv[j].Present {
			return adv[i].Present // live collisions first
		}
		if adv[i].Verdict != adv[j].Verdict {
			return adv[i].Verdict == VerdictIncompatible // worst first
		}
		return adv[i].Other < adv[j].Other
	})
	p.Collisions = adv
	for _, c := range adv {
		p.Warnings = append(p.Warnings, c.warning())
	}
}

// warning renders one advisory as an honest, actionable line: it says what to DO
// (install sequentially / do not install both), never merely that a conflict exists.
func (c Advisory) warning() string {
	where := "not currently installed here"
	if c.Present {
		where = "ALREADY INSTALLED on this machine"
	}
	switch c.Verdict {
	case VerdictIncompatible:
		return fmt.Sprintf("INCOMPATIBLE with %q (%s): %s — do not install both", c.Other, where, c.Reason)
	default:
		return fmt.Sprintf("needs-ordering with %q (%s): %s — install them SEQUENTIALLY, never concurrently (not refused: serialization is the remedy)", c.Other, where, c.Reason)
	}
}
