// Package applyplan is the reconcile engine: it computes the pure desired-vs-
// detected diff (Plan), derives the active-method sets that price the move, and
// builds the cr2 ReconcileBrief an `apply` run reports back. It is a core LEAF
// that imports ONLY internal/core/policy, internal/core/snapshot, and the
// standard library — never engine and never a presentation/TUI package
// (VAL-RECONCILE-004). The effective-multiplier math is done by the CALLER
// (engine.EffectiveMultiplier over ActiveSets) and passed into
// BuildReconcileReport as floats, so this package stays engine-free and is
// reusable verbatim by the CLI, the SPA preview, and the spine.
//
// The BUILDER that shapes a policy.CentralReport (BuildReconcileReport) imports
// policy one-directionally — that is the deliberate cycle break: apply depends
// on the report shape, and the report shape (policy.ReconcileBrief) depends on
// nothing (DESIGN §2, ADR-T1-2).
package applyplan
