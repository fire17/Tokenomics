# Tokenomics — Release Notes

Newest first. Each entry: **version · date · summary**, then bullets of what changed.
The `--dev` auto-reload banner surfaces the **latest** entry (version + build id + what changed).
**Discipline:** update this file and bump `internal/version.Version` whenever meaningful changes land.

---

## v0.1.4 — 2026-07-01 · recommendations view + banner controls

- **Recommendations view redesign** — dropped the redundant "active / not present" row text (the status dot + color already say it); selected recs' descriptions now render in a color-tinted panel **split to the right** of the list that resizes with the window, **auto-hides when too narrow** (< 34 cols leftover), and **toggles with `p`** (superseding the bottom notes when shown, which return when it's hidden).
- **Banner color modes** — the default is now the classic **cyan→purple static** gradient in the **roman** font; **`C`** cycles to a dynamic **narrow score-band** (via `gradient.NarrowBand` — a ~2-hue slice that slides with your × : low red-orange → high blue-violet, not a full sweep), forceable at launch with **`--dynamic-colors`**, and the choice persists.
- **Animated banner color modes** — the `C` cycle now runs **static · dynamic score-band · scroll (rainbow flow) · hue-cycle · pulse (breathing) · wave (shimmer)**, driven by a flicker-free ~15fps tick that runs **only while an animated mode is active** (zero idle cost); the chosen mode persists.
- **Dynamic-colors previews your resolution** — in the score-band mode, space-selecting recs keys the banner off the **projected** × (the Projection panel's total), sliding the hue toward the outcome; reverts to current when nothing's selected.
- **Status next-best-action reframed** — "+Rec → ×N total (~$/mo)" so the × reads as the projected **compounding total**, not the rec's standalone ×.
- **Help overlay redesigned** — the `?` keybindings are now **grouped by purpose**, plus a **scrollable release-notes panel showing every version** (from the embedded RELEASE_NOTES.md, refreshing on reload; `j/k/g/G` to scroll) — the in-CLI release-notes view (#38).
- _(next: mouse support, responsive width, per-font glyphs + glyph-name, single-screen questionnaire, tips mechanism.)_

## v0.1.3 — 2026-07-01 · AutoCompact — cap context via native compaction

New companion skill **AutoCompact**: cap Claude Code context by triggering Claude Code's *own* native auto-compaction earlier (e.g. at 50% of the model window) instead of letting it grow to ~99% full — the suite's "Automatic Compaction at ~50%" recommendation, made real. Long contexts re-bill the whole prefix every turn, so an earlier native compaction is usually cheaper and no worse.

- **`/autocompact` skill** (installed at `~/.claude/skills/autocompact` → `AutoCompact/skill/`): `/autocompact 50`, `... --all`, `... --project`, `default on|off`, `off`, `status`.
- **Native mechanism** — writes `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` into `settings.json` (a % of the model's *real* window, so `50` means ~500k on a 1M model and ~100k on a 200k model alike). Verified against the Claude Code v2.1.x binary: compaction fires at `min(floor(window * pct/100), window - 13000)`. Reuses **CC's own native compaction** — no hooks, no keystroke injection; a bad override is ignored (only honoured for `0 < pct <= 100`).
- **Scope** (default is **local, not global**): a bare `/autocompact 50` writes this project's `.claude/settings.local.json` (never your global settings); `--project` is committable (team-wide); `--all` is user-global. Precedence local > project > user. Newly-spawned sessions only (settings load at launch; running sessions untouched). Caps below 10% require `--force`.
- **`status`** reports the configured caps plus live per-session context% via **cship** snapshots.
- Engine `skill/autocompact.py`: atomic, key-preserving `settings.json` writes; **16 stdlib tests green**.

## v0.1.2 — 2026-07-01 · economics surfaced + roman glyphs

- **Subsidized-$ KPI** in the top bar — the free $/mo your plan subsidizes.
- **Score-driven rainbow banner gradient** — red→violet by your tokenomics × (log-normalized).
- **PowerShell shame line** on launch (rotating, random color; POSIX unaffected).
- **`t` prefix glyphs**: your exact 17-glyph set, hand-drawn in the **roman** banner style.
- Reconciled the status-bar and Projection $/mo estimates; **wasted%** now from the real headroom metric.
- Space-selecting an already-active rec now shows an "already active" projection note.

## v0.1.1 — 2026-07-01 · dev-mode + live reload

- **Dev-mode auto-reload** (`--dev`, or `ctrl+r` to toggle): when the binary is rebuilt, the CLI re-execs seamlessly in the same terminal and reopens the view you were on (~0.1s). Footer shows `dev ●`.
- **This reload banner** — shows the version + build id + what changed on every reload (pulled from this file).
- Landing under the hood (UI wiring next): Codex per-model pricing (Codex ≈ $194.87, was $0), free/subsidized-tokens KPI, rainbow-gradient math, shell/OS detection, tips content.

## v0.1.0 — 2026-07-01 · feel-test build

First feel-test build of the personal CLI. Highlights so far:

- **Startup**: 5.7s → **0.11s warm** (per-file parse cache keyed by path+mtime+size, parallel parsing).
- **Banner**: switchable FIGlet fonts (`f`), font-native `ï` toggle (`i`), big banner-scale prefix-glyph art (`t`).
- **Dashboard**: top-bar KPI strip, cost heat-coloring, actionable $-callouts, 14-day sparklines.
- **Navigation**: help overlay (`?`) + vim keys, rating drill-down (`r`), watch mode (`w`, flicker-free), side-by-side compare with $ deltas.
- **Projection**: `space`-select recs → full-width compounding-formula panel pinned above the status bar → mock submit (`s`).
- **Economics**: Codex per-model pricing added (gpt-5.4, gpt-5.3-codex, gpt-5.2-codex, gpt-5.4-mini now priced; Codex total ≈ **$194.87**, previously under-reported at $0).
- **Core (landing)**: tips content, shell/OS detection, free/subsidized-tokens KPI, rainbow-gradient color math.
