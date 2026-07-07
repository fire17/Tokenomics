# Licensing

Tokenomics is **open-core**. Two licenses apply, split by directory:

| Component | Directories | License |
|---|---|---|
| **Tokenomics core** — CLI, TUI, engine, headless verbs, everything not listed below | `cmd/tokenomics/`, `internal/core/`, `internal/tui/`, `internal/wire/`, `internal/version/`, `man/`, `scripts/`, repo root | [Apache License 2.0](LICENSE) |
| **Tokenomics Enterprise** — control-plane server, admin store, admin SPA | `cmd/tokenomicsd/`, `internal/server/`, `internal/store/`, `web/` | [Business Source License 1.1](LICENSE-ENTERPRISE) |

## What this means in practice

- **The core product is genuinely open source** (Apache-2.0): use it, modify it,
  embed it, ship it commercially — with the standard attribution and patent terms.
- **The Enterprise components are source-visible but commercial**: free for any
  non-production purpose (development, testing, evaluation, personal use,
  education). **Production use requires a commercial license** — contact
  <agibingo@gmail.com>.
- Each BUSL-licensed version **automatically becomes Apache-2.0 on its Change
  Date** (2030-07-07 for the current version), so nothing stays closed forever.

## Boundary

The core never imports the Enterprise directories (enforced by the
architecture test in `internal/core/arch/`; only `_test.go` files may cross
the boundary, and tests are not part of any distributed binary). The
`tokenomics` CLI/TUI binary is built purely from Apache-2.0 code.

## Contributions

By contributing to this repository you agree that contributions to core
directories are licensed under Apache-2.0 and contributions to Enterprise
directories under BUSL-1.1, in each case with the right for the Licensor to
relicense as described above.
