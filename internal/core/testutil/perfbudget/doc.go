// Package perfbudget is the Phase-gated performance-budget registry (ADR-Q4,
// VAL-TEST-009/010). It defines the budget data model, loads the checked-in
// bench-budgets.json, and evaluates an observed measurement against a budget with
// the comparison DIRECTION fixed by the budget's Kind — the finding-fix that a
// raw byte/time value is ambiguous (a throughput FLOOR asserts observed >=, an
// RSS/latency CAP asserts observed <=).
//
// A budget carries a Phase: Phase-1 budgets are measured now; Phase-3 budgets
// target binaries that do not exist yet (agent/server/SPA/full-sync) and are
// honest `t.Skip("phase-3")` seams — never speculatively measured.
//
// Build-time helper package: standard library only, off the product hot path.
package perfbudget
