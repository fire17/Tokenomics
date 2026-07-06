// Command covercheck is the machine-checked coverage gate (VAL-TEST-001/002,
// ADR-Q3/Q14). It reads the two-tier ledger `coverage-targets.md`, measures
// `go test ./...` per-package statement coverage, writes `cover-report.txt`
// (per-package floor table + a `go tool cover -func` breakdown), and exits
// non-zero when:
//
//   - any Tier-1 package is below its DESIGN §2.1 line-% floor (VAL-TEST-001); or
//   - the no-regression ratchet is enabled and a Tier-1 package regresses more
//     than 1.0 pp versus the freshly-measured base ref origin/main (VAL-TEST-002).
//
// Tier-2 (presentation) packages carry no line-% mandate and are exempt from both
// checks. A package absent from the base ref is treated as base 0.0 (bootstrap),
// so nothing can regress below what does not yet exist.
//
// Coverage measurement deliberately does NOT fail on a test failure: correctness
// is the job of `make test`/`make race`. covercheck records whatever coverage was
// produced and judges only floors + ratchet. A MISSING Tier-1 package (build
// broken, no coverage produced) still fails the floor check, so a broken build
// cannot sneak past.
//
// Flags:
//
//	-ratchet=false   skip the origin/main regression comparison (floors only)
//	-base=<ref>      base ref for the ratchet (default origin/main; env COVER_BASE_REF)
//	-o=<file>        report output path (default cover-report.txt)
//
// It is a build-time tool: standard library only, off the product hot path.
package main
