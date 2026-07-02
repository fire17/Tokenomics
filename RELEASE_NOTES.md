# Tokenomics — Release Notes

Newest first. Each entry: **version · date · summary**, then bullets of what changed.
The `--dev` auto-reload banner surfaces the **latest** entry (version + build id + what changed).
**Discipline:** update this file and bump `internal/version.Version` whenever meaningful changes land.

---

## v0.1.13 — 2026-07-02 · 0SHOT-DISTILATION pinned atop recommendations (mock placeholder)

- **New recommendation `0SHOT-DISTILATION`** pinned to the **very top** of the recommendations list (rank 0, above plan-arbitrage). Currently a clearly-marked **mock placeholder** (○ not-installed, mock ×2) pending real details — flavor draws on *Early HF Waves OPT* and patterns from the Creations registry (nexus · AutoCompact · tracks · doctrine · cship · identify). Multiplier kept deliberately modest so it doesn't skew the live next-best-action or savings math. (feel-test — details TBD)

## v0.1.12 — 2026-07-02 · live rec active-set · band-width on scroll/wave · release notes in Settings

- **Recommendations: 3-state dot + live tokenomics** — the `[ ]`/`[x]` is replaced by a status **dot**: **○ not installed · ● white = available but inactive · ● green = active**. Press **space** on an available rec to toggle it, and the tokenomics recomputes **live from your effective active set** everywhere — top-bar ×, banner score color, projection, status line, and the compare "CURRENT" baseline (new `engine.EffectiveMultiplier` seam reusing the compounding engine). Deactivate an active rec and its multiplier drops out of every number. (#11)
- **Band-width now bends the scroll + wave modes too** — narrower band = the flowing hues bunch closer, wider = a denser multi-cycle rainbow; `+0%` = the current full rainbow (identical). (#10)
- **Release notes moved into Settings** — `?` is now **keybindings-only** (with a navigation group so `c` compare · `r` rating · `m` recs show from any view); the full release notes now live in a **scrollable, mouse-supported pane in `S` Settings**. Fixed two stale `?` entries. (#12)

## v0.1.11 — 2026-07-02 · hue-shift slider

- **Hue-shift slider** — a new Settings control that rotates the **entire banner gradient around the color wheel** (`−180°` · `+0°` center/default · `+180°`), applied to the static cyan→purple gradient **and** every dynamic/animated mode; `+0°` is **pixel-identical** to the current colors. Aligned + mouse click/drag like the other sliders, persisted, reset→0°. (#9)

## v0.1.10 — 2026-07-01 · slider tuning: ±300% band-width · 0.01×–10× speed · fixed mouse + aligned

- **Band-width range ±300%** — the slider now spans **−300% … +0% (default/center) … +300%**, ~15% per notch, so each tick visibly spreads/compresses the banner. The signed offset is the persisted source of truth; **+0% stays pixel-identical** to the classic look. (Past +100% the dynamic score-band is already full-spectrum, so beyond that it's the static banner that keeps spreading.)
- **Animation speed 0.01×–10×** — a geometric ladder (with 1.0 still a real notch) covering very-slow to very-fast, always smooth (constant framerate).
- **Fixed the band-width slider's mouse** — the handle now lands exactly where you click (a stray `closer ` label had shifted its track ~7 cells right), and **all three slider tracks are aligned** to the same column. (#8)

## v0.1.9 — 2026-07-01 · band-width slider (static + dynamic) · smooth animation at any speed

- **Band-width is now signed & centered** — the settings slider centers at **`+0%` = today's exact default** (pixel-identical), left of center pulls the gradient colors **closer together**, right spreads them **farther apart**. It now drives **both** the static cyan→purple banner **and** the dynamic score-band, recolors the banner **live** as you drag, and reset snaps to center. Sliders are longer (41 cells), finer (0.05 steps), with a centered handle. (#6)
- **Animation speed no longer sacrifices smoothness** — anim-speed now scales how fast the animation *progresses*, decoupled from the frame rate: the tick stays a constant ~15fps, so even the slowest setting **glides smoothly** instead of getting choppy/steppy. Speed 1.0 is identical to before. (#7)

## v0.1.8 — 2026-07-01 · settings sliders + mouse · keybindings audit

- **Settings sliders + mouse** — numeric settings (animation speed, gradient band-width, watch interval) now render as **sliders**; in fullscreen you can **click or drag** a slider to set the value, click a boolean to toggle, click an enum to cycle (keyboard `←/→` · `-/+` still work). (#4)
- **Keybindings audit** — the `?` help overlay, per-view footer hints, and the CLI `--help` are reconciled to the **real current keys** across every view (menu `p`→`d` details; added `n/N` jump · `x` insights · `y` yank · `/` spotlight; dev-mode-default wording), and a dead dashboard `S` sparkline binding (shadowed by the global settings key) was fixed. (#5)

## v0.1.7 — 2026-07-01 · dev-mode default · recommendations-view refinements

- **Dev-mode auto-reload ON by default** (feel-test phase) — plain `tokenomics` now re-execs on a rebuild and shows this release-notes reload banner; pass `--dev=false` or press `ctrl+r` to disable.
- **Recommendations mouse-scroll** — when the whole rec list fits, the wheel moves the **selection** (like ↑/↓); when it overflows, the wheel **scrolls** the list. (Previously the wheel was dead in this view.) Fullscreen-only, mirroring the dashboard.
- **Details section** — the right descriptions panel is now titled by the focused recommendation's name (e.g. `Auto-compaction · Details`); it auto-shows only when the terminal is **wide enough**, is **hidden entirely when too narrow** (no more falling to the bottom), and toggles with **`d`** (force-opens even when narrow; `d` again or `esc` closes; `esc` closes it before backing out). Supersedes the old `p` toggle.

## v0.1.6 — 2026-07-01 · settings view · rec authoring · all UX backlog

Three parallel workflow tracks (each built in an isolated git worktree, merged sequentially):

- **Settings view (`S` / `,`)** — a dedicated in-CLI settings screen with **live preview** + reset-to-defaults, consolidating every persisted preference in one place. Headline controls: **animation speed** (scales the animation tick — faster/slower scroll/hue/pulse/wave) and **gradient band-width** (narrow = colors sit closer together, wide = farther apart, parameterizing `gradient.NarrowBand`); also now persists the previously in-memory-only `ï` wordmark toggle + prefix glyph. (#52)
- **Local recommendation authoring (`a` in the recs menu)** — draft a full new recommendation (name, URL, multiplier **value-or-range**, description, use-case, per-harness install/prep/activate scripts + skills), saved to a safeio-guarded user catalog under your config dir and merged into the live catalog so it shows up in recs/compare/projection with correct compounding. Enterprise-independent. (#36)
- **All 20 parked UX backlog ideas** — jump-to-next-actionable (`n`/`N`), first-run quick-wins card, efficiency streak flame, sparkline metric toggle + anomaly spike annotation, confidence-aware savings range, goal KPI bullet graphs, data-freshness stamp, unit-economics normalizer, yank/export summary (`y`, OSC 52), type-ahead model spotlight, peer percentile bands, reactive rating mascot, odometer + milestone confetti, path-to-next-grade coach, avoidable-spend pareto, ranked-for-you recs, cache-composition stacked bar, compaction headroom gauge, budget runway forecast — the read-only insight panels toggle with **`x`** so the dashboard stays uncluttered.

## v0.1.5 — 2026-07-01 · TUI polish batch

- **Mouse support** — in fullscreen, the wheel scrolls the dashboard **view** (never the selection); inline mode keeps native terminal text-selection.
- **Responsive dashboard width** — the four panels (system·usage / rating·recs) now lay into a 2-column grid **per row**: each pair goes side-by-side the moment it fits the terminal (measured from the panels' own natural widths, so nothing wraps or overflows) and stacks otherwise. Wide windows use the horizontal space and scroll less; narrow terminals keep the single stacked column; piped/static output is unchanged.
- **Glyph name in the footer** — the active `t`-prefix glyph now shows **by name** on the always-visible left edge (e.g. `glyph: ◆ filled diamond`), so you can tell which one to make the default; keybindings keep footer priority and nothing clips.
- **Compare view fills the terminal width** — the side-by-side comparison columns now spread to fill the window (width split evenly across columns, clamped to a legible min/max) instead of a fixed 24-wide, so wide terminals show full recommendation titles without truncation; narrow terminals and piped/static output keep the fixed width. (#51)
- **Top-bar projected-× arrow caveat** — when you space-select recs, the KPI strip reads `tokenomics ×cur → ×proj (if applied)` with a dim caveat, keyed off the same projected total as the Projection panel + banner preview; the measured rating **letter** is intentionally left unchanged (it's a usage rubric, not a function of ×).
- **Per-font glyph sets** — the `t`-prefix glyph art now renders in **each banner font's own idiom** (alligator2's diagonal `:+:`/`+#+`/`###` bricks, slant's right-leaning `/ _ \` strokes, standard's upright `_ | / \ ( )`, small's thin single-stroke) and **auto-switches when you change the font with `f`**; any (font, glyph) pair without custom art falls back to the roman art, so the banner never breaks. All 17 glyphs authored for all 4 non-roman fonts. (#49)
- **Tips/hints mechanism** — the rotating `tip · …` line is now fully-featured: **`T`** advances to the next tip, **`H`** hides/shows the line, and both are **persisted** (the rotation continues across launches instead of being random; a hidden line stays hidden). Every tip was **audited for accuracy** — 10 that referenced things that don't exist (a false `c`=clipboard, phantom `tab`/`x`/`/`/`d`/`v`/`o` keys, a wrong `--headless` flag) were rewritten to real features; **25 true tips** total, each cross-checked against the actual keybindings. (#35)
- **Single-screen questionnaire** — the first-run setup is now **one screen** instead of one-question-at-a-time: every field shows at once (single-selects render **horizontally** to stay compact), **tab / shift+tab** moves between them, **Enter or ctrl+s** submits the whole form, and **esc** cancels. Conditional prompts update live — the cross-harness question renames itself the instant you pick your primary driver. (#17)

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
