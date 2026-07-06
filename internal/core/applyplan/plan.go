package applyplan

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"time"

	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/snapshot"
)

// Action is what a Step would do to converge one recommendation (DESIGN §3.3).
type Action string

const (
	// ActionEnsure installs/enables a required rec that is not present.
	ActionEnsure Action = "ensure"
	// ActionForbid removes a forbidden rec that IS present (enforcement is
	// deferred in Phase-1 — the step is planned and reported, never executed).
	ActionForbid Action = "forbid"
	// ActionNoop is a converged rec — nothing to do.
	ActionNoop Action = "noop"
)

// Step is one recommendation's planned action. It is data-only: Setup carries
// the per-harness install/prep/activate scripts a Phase-2 executor would run,
// and SetupHash is their content hash (the Phase-2 hash-pin gate). Both are
// populated only on an ensure step whose catalog entry ships Setup scripts;
// the shipped catalog ships none, so today they are nil/"" and every Plan is
// byte-stable (DESIGN §10).
type Step struct {
	RecID     string                           `json:"rec_id"`
	Action    Action                           `json:"action"`
	Reason    string                           `json:"reason"` // "desired-absent" | "forbidden-present" | "compliant"
	SetupHash string                           `json:"setup_hash,omitempty"`
	Setup     map[string]snapshot.HarnessSetup `json:"setup,omitempty"`
}

// PlanResult is the pure diff of a policy against detected machine state (the
// value Plan() returns; the type is renamed to avoid a Go type/func name clash). Steps are
// sorted by RecID so the Plan is deterministic (repeated calls yield byte-
// identical output — VAL-RECONCILE-001). Actionable counts the ensure+forbid
// steps; Actionable==0 means the machine is already converged (VAL-RECONCILE-002).
type PlanResult struct {
	PolicyRev  string `json:"policy_rev"`
	Steps      []Step `json:"steps"`
	Actionable int    `json:"actionable"`
}

// Plan computes the pure, deterministic diff of pol against the detection-driven
// catalog presence in snap (VAL-RECONCILE-001). It is a pure function — no I/O,
// no mutation — of (policy, snapshot): the Action is ensure (required && !present),
// forbid (forbidden && present), else noop, keyed on each tool's Resolved() state
// so a v1 policy migrates identically. Steps are RecID-sorted. now is accepted for
// interface symmetry with the executor path (a Plan carries no timestamp) and is
// intentionally unused — the diff must not depend on wall-clock, or it would not
// be idempotent.
func Plan(pol policy.Policy, snap snapshot.Snapshot, now time.Time) PlanResult {
	_ = now // a pure diff is time-independent (idempotency, VAL-RECONCILE-002)
	cat := indexCatalog(snap)

	steps := make([]Step, 0, len(pol.Tools))
	actionable := 0
	for _, tp := range pol.Tools {
		state := tp.Resolved()
		entry, known := cat[tp.ID]
		present := known && entry.Present

		var action Action
		var reason string
		switch {
		case state == policy.StateRequired && !present:
			action, reason = ActionEnsure, "desired-absent"
		case state == policy.StateForbidden && present:
			action, reason = ActionForbid, "forbidden-present"
		default:
			action, reason = ActionNoop, "compliant"
		}

		st := Step{RecID: tp.ID, Action: action, Reason: reason}
		// Carry the executor's payload only for an actionable install (ensure):
		// forbid removes and noop is converged, so neither needs Setup. The
		// shipped catalog ships no Setup, so this is nil/"" today (byte-stable).
		if action == ActionEnsure && known && len(entry.Setup) > 0 {
			st.Setup = entry.Setup
			st.SetupHash = hashSetup(entry.Setup)
		}
		if action != ActionNoop {
			actionable++
		}
		steps = append(steps, st)
	}
	sort.Slice(steps, func(i, j int) bool { return steps[i].RecID < steps[j].RecID })

	return PlanResult{PolicyRev: pol.Rev, Steps: steps, Actionable: actionable}
}

// ActiveSets derives the (current, desired) rec-id→bool maps the caller feeds to
// engine.EffectiveMultiplier (VAL-RECONCILE-003). current is detected presence;
// desired is current with every `required` id forced ON and every `forbidden` id
// forced OFF (`optional` is left at its detected value). It is the SOLE place the
// desired active-set is derived, so the CLI, the SPA preview, and the spine all
// price the same move (P12). Both maps include every detected catalog id (so the
// effective multiplier reflects the real machine) plus every policy id (so an
// unknown policy id still appears, at false).
func ActiveSets(pol policy.Policy, snap snapshot.Snapshot) (current, desired map[string]bool) {
	current = map[string]bool{}
	desired = map[string]bool{}
	for _, e := range snap.Catalog {
		current[e.ID] = e.Present
		desired[e.ID] = e.Present
	}
	for _, tp := range pol.Tools {
		cur := current[tp.ID] // false when the id is not in the catalog
		current[tp.ID] = cur  // ensure the key exists for a policy-only id
		switch tp.Resolved() {
		case policy.StateRequired:
			desired[tp.ID] = true // force on
		case policy.StateForbidden:
			desired[tp.ID] = false // force off
		default: // StateOptional — never enforced, tracks detection
			desired[tp.ID] = cur
		}
	}
	return current, desired
}

// indexCatalog maps catalog entries by id for O(1) presence probes.
func indexCatalog(snap snapshot.Snapshot) map[string]snapshot.CatalogEntry {
	m := make(map[string]snapshot.CatalogEntry, len(snap.Catalog))
	for _, e := range snap.Catalog {
		m[e.ID] = e
	}
	return m
}

// hashSetup returns a stable content hash of a Setup map (the Phase-2 hash-pin
// input), or "" when there are no scripts. It hashes the deterministic JSON
// encoding (encoding/json sorts map keys), so the same scripts always hash to the
// same value regardless of map iteration order.
func hashSetup(m map[string]snapshot.HarnessSetup) string {
	if len(m) == 0 {
		return ""
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
