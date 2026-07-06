package policy

// This file defines the cr2 reconcile TYPES (RES-5). Only the data shapes live
// here — policy stays a leaf (imports only stdlib + snapshot + yaml, never
// applyplan/engine/tui; VAL-POLICY-025). The BUILDER that populates a
// ReconcileBrief from an apply run — applyplan.BuildReconcileReport — lives in
// package applyplan, which imports policy one-way. That is the deliberate cycle
// break: apply depends on the report shape; the report shape depends on nothing.

// RecOutcome is one recommendation's post-apply verdict inside a ReconcileBrief
// (RES-5, VAL-POLICY-021). It uses the OWNER's typed enum/bool shape — State is
// a typed policy.State and Known/Detected/Compliant/PendingRestart are booleans
// — NOT the phantom applyplan.Report/RecCompliance string `desired`/`detected`
// fields that spine/T2/T3 sketched (RECONCILIATION §5.3; that type never
// existed in the owner's design). Compliant is computed via Verdict, so it is
// the same primitive the `policy` report uses.
//
//	Detected      — the tool is present on the machine (post-apply reality).
//	Known         — the id resolves against the recommendation catalog.
//	PendingRestart— present but not yet effective (installed this run, awaiting
//	                a harness restart); a required tool in this state is not-yet-
//	                compliant.
//	Err           — a per-rec apply error, omitted when empty. It is a short,
//	                secret-free summary (never a raw command line, path, or URL).
type RecOutcome struct {
	ID             string `json:"id"`
	State          State  `json:"state"`
	Known          bool   `json:"known"`
	Detected       bool   `json:"detected"`
	Compliant      bool   `json:"compliant"`
	PendingRestart bool   `json:"pending_restart"`
	Err            string `json:"err,omitempty"`
}

// Violation is a non-rec policy violation surfaced in a ReconcileBrief (RES-5,
// VAL-POLICY-022): e.g. sensitive work detected on a disallowed auth mode. Both
// fields are omitempty and the block is omitted entirely when there is no
// violation (ReconcileBrief.Violations is omitempty). Detail MUST be secret-free
// — a glob-match / policy summary, NEVER the raw git remote URL or any
// credential (AGENTS.md hard rule #6).
type Violation struct {
	Kind   string `json:"kind,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// ReconcileBrief is the embedded apply-phase result attached to a cr2
// CentralReport (RES-5, VAL-POLICY-020). It serializes field-for-field to the
// keys policy_rev, applied_rev, per_rec, violations (omitempty), converged,
// from_cache, eff_current, eff_desired, delta, formula.
//
//	PolicyRev  — the desired policy's rev this apply targeted.
//	AppliedRev — the rev actually converged to (equals PolicyRev on success;
//	             may lag when applied --from-cache against a stale desired.json).
//	PerRec     — per-recommendation outcomes (RecOutcome).
//	Violations — non-rec violations (omitted when none).
//	Converged  — every required rec is compliant and no forbidden rec is present.
//	FromCache  — the desired state came from the verified local cache, not a live
//	             fetch (apply --from-cache, exit-5 path).
//	EffCurrent — the effective tokenomics multiplier of the detected active set.
//	EffDesired — the effective multiplier the desired policy would achieve.
//	Delta      — EffDesired / EffCurrent (a ratio; 1.0 when already converged).
//	Formula    — the verbatim ASCII derivation of Delta, for auditability.
type ReconcileBrief struct {
	PolicyRev  string       `json:"policy_rev"`
	AppliedRev string       `json:"applied_rev"`
	PerRec     []RecOutcome `json:"per_rec"`
	Violations []Violation  `json:"violations,omitempty"`
	Converged  bool         `json:"converged"`
	FromCache  bool         `json:"from_cache"`
	EffCurrent float64      `json:"eff_current"`
	EffDesired float64      `json:"eff_desired"`
	Delta      float64      `json:"delta"`
	Formula    string       `json:"formula"`
}
