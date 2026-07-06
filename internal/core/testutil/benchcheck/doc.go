// Command benchcheck is the perf-budget gate (VAL-TEST-009, ADR-Q4). It loads
// bench-budgets.json, measures every Phase-1 budget, checks each observed value
// against its budget with the direction fixed by BudgetKind (LatencyCap/RSSCap
// observed <=, ThroughputFloor observed >=) and a 10% regression tolerance, writes
// a benchstat-comparable bench.txt, and exits non-zero on any regression.
//
// Phase-3 budgets (agent/server/SPA/full-sync) are NOT measured here — they are
// honest skip stubs (see internal/core/testutil/perfbudget/phase3_test.go,
// VAL-TEST-010); benchcheck lists them as skipped.
//
// In-process budgets (engine.Assemble, Snapshot.JSON, parse throughput, 16MB
// drain, cache hit) are measured by calling the core packages directly. The two
// CLI-process budgets (warm/cold startup, peak RSS) build the binary and time a
// real headless run. Build-time tool: imports core packages only.
package main
