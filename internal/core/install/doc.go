// Package install is the per-recommendation install engine (endgame P2a).
//
// Today the shipped catalog is diagnose-only: recommendations carry a
// registry.HarnessSetup slot but zero scripts (mission-002 GAP-001), so
// `apply --execute` reports "no-setup" for every rec. This package adds the
// missing structure: a typed per-rec InstallSpec (requirements, ordered steps,
// declared filesystem effects, activation signatures, rollback) and a PURE,
// deterministic planner that turns a spec into a Plan — the dry-run artifact
// describing exactly what WOULD run and what it WOULD touch.
//
// SAFETY: this package plans, it never executes. It performs no I/O at all —
// no exec, no filesystem writes, no network. Real execution is a consent-gated
// mechanism that must first be signed off by the owner, because installing a
// rec ultimately writes into harness directories (~/.claude/skills, mcpServers
// entries) while CLAUDE.md hard rule 2 declares harness data READ-ONLY. That
// fork is documented, not resolved, in .deify/endgame-mission/P2A-INSTALL-ENGINE.md
// §4. Until it is resolved, Plan is the only path and `recs install --execute`
// is refused.
//
// Reuse, don't rebuild (ADR-E8): the activation check is detect.Signature (the
// same presence tests the detector already evaluates, so "installed" and
// "detected" can never disagree), and the content-hash discipline mirrors
// applyplan.SetupHash / policy.ToolPolicy.Pin.
package install
