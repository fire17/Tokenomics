# Flake-quarantine ledger (ADR-Q2)

Quarantine is **visible and budgeted** — there is no silent `t.Skip` for a flaky test.
A test that is known to flake is listed in the table below; the quarantine gate then
holds it to a hard budget on every build.

## Two-stage gate

- **Stage 1 — `make ci` (fast, per-merge, VAL-TEST-013).** Every quarantined test runs
  `-count=20 -p 1 -parallel 1`. The build is **red on any single failure** (0-in-20
  required). At n=20 the only distinguishable threshold is zero (one failure = 5%), so the
  fast gate demands a clean 20.
- **Stage 2 — nightly `make test-pty-load` (VAL-TEST-014).** The quarantined PTY suite runs
  `-count=400 -p 1 -parallel 1` **under a quantified CPU stressor** (`N = GOMAXPROCS`
  busy workers pinning aggregate CPU ≥ 90%). It is **red if loaded failures > 2** (rate
  > 0.5%, resolvable at n=400) or if the load-induced failure-rate gap exceeds 0.5 pp vs
  the unloaded run. A test is "deflaked" only when its under-load rate stays within 0.5 pp
  of its unloaded rate (both at n=400).

Both stages are driven by the same tool (`internal/core/testutil/quarantine`) reading THIS
file, so the ledger is the single source of truth. PTY-tagged tests are run with `-tags pty`
automatically.

## Ledger

The **target state is EMPTY** — a flake is meant to be root-caused and removed, not parked
here forever. Each row is `package | test | reason | flake-rate | quarantine-date | owner`.
The `test` column is a Go test-name regexp anchored by the gate (`^<test>$`).

| package | test | reason | flake-rate | quarantine-date | owner |
|---|---|---|---|---|---|
<!-- (empty — no tests are currently quarantined for the -count=20 flake gate) -->

## Race-lane exclusion (documented, visible — not a silent skip)

One teatest is quarantined **from the `-race` lane only**, and runs normally in
every other lane:

- `internal/tui` · `TestCompare_Teatest_ColumnsToggleAddRemove` — the heaviest
  teatest (open → toggle → add two mocks → remove). Its rapid `tm.Send()` key
  sequence makes **no progress under the race detector** (a teatest/charm-v2
  interaction-timing artifact — **no `DATA RACE` is ever reported**, and it passes
  100% in <1s without `-race`). It `t.Skip`s under `-race` with a printed reason
  (guarded by the `raceDetectorOn` build-tag seam) and is **fully exercised in the
  default lane** (`make test` / `make cover-check`), so its behavior + coverage are
  proven there. This keeps `make race` green (VAL-TEST-006) without masking a real
  product race. It is NOT a `-count=20` flake-ledger entry because it is
  deterministic (never flaky) in the lanes where it runs.

> **Root-cause first (ADR-Q2/Q8).** The PTY suite's historical flake source — `--dev`
> defaulting ON (live-dir read + `syscall.Exec` re-exec) — was fixed at the root
> (env-pin + `--dev=false` + `//go:build pty` segregation + serialize + fixed `Now`), NOT
> papered over with `-count` retries. This ledger is the safety net for anything that slips
> past that fix, with a hard budget instead of a silent skip.
