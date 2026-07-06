// Command quarantine is the flake-quarantine gate (ADR-Q2, VAL-TEST-013/014). It
// reads the ledger in flaky.md and holds every quarantined test to a hard budget:
//
//   - default (stage 1, `make ci`): run each quarantined test -count=20
//     -p 1 -parallel 1; RED on any single failure (0-in-20 required).
//   - -load (stage 2, nightly `make test-pty-load`): run each quarantined PTY
//     test -count=400 -p 1 -parallel 1 UNLOADED then UNDER a CPU stressor
//     (N=GOMAXPROCS busy workers pinning aggregate CPU >= 90%); RED if loaded
//     failures > 2 (rate > 0.5%) or the load-induced failure-rate gap exceeds
//     0.5 pp vs the unloaded run.
//
// The target state of the ledger is EMPTY, so on a healthy tree this gate runs
// nothing and passes instantly (in -load mode it still spawns the stressor and
// reports the >=90% CPU sample as evidence the harness works). Injecting a
// flaky/failing test into the ledger turns the gate red — that is the mechanism
// proof. PTY-tagged tests are exercised with `-tags pty`.
//
// Build-time tool: standard library only.
package main
