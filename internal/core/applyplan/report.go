package applyplan

import (
	"fmt"
	"sort"
	"time"

	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/snapshot"
)

// BuildReconcileReport shapes the cr2 policy.CentralReport an `apply` run reports
// back (VAL-RECONCILE-010). It is THE cycle break: it imports policy one-way (the
// report TYPES live in the policy leaf, the BUILDER lives here) so no import cycle
// forms. It returns a report whose Reconcile brief is populated (never nil on this
// path), whose per-rec verdicts route through the single policy.Verdict primitive,
// and whose top-level Tools[]/Summary are PROJECTED FROM THE SAME per-rec verdicts
// (VAL-RECONCILE-012) — so Tools[i].Compliant is identical to the matching
// per_rec[].Compliant and Summary.FullyCompliant is identical to Reconcile.Converged
// by construction, and the spine may read either surface.
//
// effCur/effDes are the effective tokenomics multipliers of the current and desired
// active sets — computed by the CALLER via engine.EffectiveMultiplier(ActiveSets…)
// and passed in, keeping applyplan engine-free (VAL-RECONCILE-004). now stamps the
// report (UTC). Sensitivity Violations are not produced here (the classifier is the
// `apply` command's wiring, W-HL-APPLY); Reconcile.Violations is left nil and, being
// omitempty, is omitted.
func BuildReconcileReport(
	pol policy.Policy, source string, snap snapshot.Snapshot,
	plan PlanResult, res ApplyResult, effCur, effDes float64,
	fromCache bool, now time.Time,
) policy.CentralReport {
	// Reuse the policy leaf's builder for the non-reconcile envelope — Host,
	// PolicyMeta (incl. the v2 rev/locks echoes), Tokenomics, Upload stub, and the
	// cr2 schema version — so those single-owner shapes are never duplicated here.
	rep := policy.BuildCentralReport(pol, source, snap, now)

	cat := indexCatalog(snap)
	outByRec := make(map[string]StepOutcome, len(res.Per))
	for _, o := range res.Per {
		outByRec[o.RecID] = o
	}

	// One loop builds BOTH per_rec and the projected Tools[] from the SAME Verdict
	// call, so the two surfaces cannot disagree (VAL-RECONCILE-012).
	perRec := make([]policy.RecOutcome, 0, len(pol.Tools))
	tools := make([]policy.ToolCompliance, 0, len(pol.Tools))
	missing, unknown := []string{}, []string{}
	var desiredCount, presentCount, compliantCount int
	converged := true

	for _, tp := range pol.Tools {
		state := tp.Resolved()
		entry, known := cat[tp.ID]
		detected := known && entry.Present
		out := outByRec[tp.ID]
		pending := out.PendingRestart

		desired, compliant := policy.Verdict(state, detected, pending)

		// Surface a per-rec error: a real executor's error, else the honest
		// enforcement-deferred note for a forbidden-present tool (DESIGN §5.3).
		errStr := out.Err
		if errStr == "" && state == policy.StateForbidden && detected {
			errStr = "forbidden-present (enforcement deferred)"
		}

		perRec = append(perRec, policy.RecOutcome{
			ID:             tp.ID,
			State:          state,
			Known:          known,
			Detected:       detected,
			Compliant:      compliant,
			PendingRestart: pending,
			Err:            errStr,
		})

		tc := policy.ToolCompliance{
			ID:        tp.ID,
			Desired:   desired,
			Present:   detected,
			Compliant: compliant,
			Known:     known,
			Note:      tp.Note,
		}
		if known {
			tc.Title = entry.Title
			tc.Category = entry.Category
		}
		tools = append(tools, tc)

		if desired {
			desiredCount++
		}
		if detected {
			presentCount++
		}
		if compliant {
			compliantCount++
		} else {
			converged = false
		}
		if desired && !detected {
			missing = append(missing, tp.ID)
		}
		if !known {
			unknown = append(unknown, tp.ID)
		}
	}
	sort.Strings(missing)
	sort.Strings(unknown)

	rep.Tools = tools
	rep.Summary = policy.ComplianceSummary{
		Total:          len(tools),
		DesiredCount:   desiredCount,
		PresentCount:   presentCount,
		CompliantCount: compliantCount,
		NonCompliant:   len(tools) - compliantCount,
		FullyCompliant: converged, // ≡ Reconcile.Converged by construction (VAL-RECONCILE-012)
		Missing:        missing,
		UnknownToolIDs: unknown,
	}

	// applied_rev is the rev actually converged to: pol.Rev on success, "" when
	// drift remains (Phase-1 keeps no apply-state store, so there is no last-good
	// rev to report — the honest value is "nothing applied").
	appliedRev := ""
	if converged {
		appliedRev = pol.Rev
	}

	rep.Reconcile = &policy.ReconcileBrief{
		PolicyRev:  pol.Rev,
		AppliedRev: appliedRev,
		PerRec:     perRec,
		Converged:  converged,
		FromCache:  fromCache,
		EffCurrent: effCur,
		EffDesired: effDes,
		Delta:      deltaRatio(effCur, effDes),
		Formula:    deltaFormula(effCur, effDes),
	}
	return rep
}

// deltaRatio is the eff ratio EffDesired/EffCurrent (ADR-15). It is 1.0 when the
// machine is already at the desired multiplier and is guarded against a degenerate
// zero/negative current (which engine.EffectiveMultiplier never produces — its
// floor is the ×1 baseline — so the guard only fires on hand-built inputs).
func deltaRatio(effCur, effDes float64) float64 {
	if effCur <= 0 {
		return 0
	}
	return effDes / effCur
}

// deltaFormula is the human-readable derivation of Delta, shipped VERBATIM so
// consumers render it and never re-derive (VAL-RECONCILE-011, claim-honesty).
func deltaFormula(effCur, effDes float64) string {
	return fmt.Sprintf(
		"delta = eff_desired / eff_current = %.6f / %.6f = %.6f",
		effDes, effCur, deltaRatio(effCur, effDes),
	)
}
