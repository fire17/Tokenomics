# Coverage ledger — two-tier floors (ADR-Q3 / DESIGN §2.1)

The Tokenomics test-coverage discipline is **two-tier** (frame challenge C4):

- **Tier 1 — correctness packages** (money / parse / contract / safety). Each carries a
  **line-% floor** AND is under the **no-regression ratchet** (VAL-TEST-002): a Tier-1
  package may not drop more than **1.0 pp** versus the freshly-measured base ref
  (`origin/main`). A package absent from the base is treated as base `0.0` (bootstrap).
- **Tier 2 — presentation packages** (TUI / render / pure-data). **No line-% mandate** —
  they are guarded by behavioral + golden tests, not a coverage number, because chasing
  line-% on render code rewards asserting on cosmetics and is brittle under feel-test churn.

`make cover-check` reads THIS FILE as the single source of truth (the table below is
machine-parsed), measures `go test ./...` per-package coverage, writes `cover-report.txt`,
and turns **red** if any Tier-1 package is below its floor or regresses > 1.0 pp.

Package keys are import paths relative to the module root `tokenomics` (the root package
itself is keyed `tokenomics`). Unlisted packages carry no floor (informational only).

## Ledger

| package | floor | tier |
|---|---|---|
| internal/core/registry | 70 | 1 |
| internal/core/safeio | 90 | 1 |
| cmd/tokenomics | 50 | 1 |
| internal/core/config | 80 | 1 |
| internal/core/snapshot | 85 | 1 |
| tokenomics | 75 | 1 |
| internal/version | 75 | 1 |
| internal/core/detect | 76 | 1 |
| internal/core/cache | 80 | 1 |
| internal/core/providers | 78 | 1 |
| internal/core/profile | 80 | 1 |
| internal/core/usercatalog | 80 | 1 |
| internal/core/data | 90 | 1 |
| internal/core/economics | 90 | 1 |
| internal/core/engine | 90 | 1 |
| internal/core/policy | 90 | 1 |
| internal/core/gradient | 0 | 2 |
| internal/tui | 0 | 2 |
| internal/core/tips | 0 | 2 |
| internal/core/arch | 0 | 2 |

> Tier-2 rows carry floor `0` purely as documentation that they are **intentionally exempt**
> from the line-% mandate (ADR-Q3); the ratchet also skips them.
