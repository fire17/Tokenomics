---
name: Tokenomics Enterprise Console
description: Calm, enterprise-clear fleet control plane for AI-harness token economics.
colors:
  bg: "#0b0e14"
  surface: "#10141d"
  card: "#161b26"
  card-2: "#1b2233"
  border: "#232b3a"
  border-soft: "#1a2130"
  text: "#e9ecf3"
  text-2: "#b7bfcf"
  muted: "#8b94a8"
  accent: "#6d84fb"
  accent-strong: "#8ba0ff"
  good: "#37c98f"
  warn: "#e8b24d"
  crit: "#ee6f6f"
  viz: "#3fc0a2"
  ring-track: "#232b3a"
  light-bg: "#f6f7fb"
  light-surface: "#ffffff"
  light-text: "#14181f"
  light-accent: "#3a52d6"
  light-good: "#0f7a53"
  light-warn: "#8a5a00"
  light-crit: "#b3261e"
typography:
  display:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif"
    fontSize: "clamp(28px, 4vw, 38px)"
    fontWeight: 660
    lineHeight: 1
    letterSpacing: "-0.03em"
  headline:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif"
    fontSize: "clamp(20px, 3vw, 26px)"
    fontWeight: 660
    lineHeight: 1.1
    letterSpacing: "-0.02em"
  title:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif"
    fontSize: "16px"
    fontWeight: 650
    lineHeight: 1.3
    letterSpacing: "-0.01em"
  body:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif"
    fontSize: "14px"
    fontWeight: 400
    lineHeight: 1.55
    letterSpacing: "normal"
  label:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif"
    fontSize: "10.5px"
    fontWeight: 650
    lineHeight: 1.2
    letterSpacing: "0.12em"
  mono:
    fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace"
    fontSize: "12px"
    fontWeight: 400
    lineHeight: 1.4
    letterSpacing: "normal"
rounded:
  xs: "5px"
  sm: "8px"
  md: "9px"
  lg: "12px"
  xl: "16px"
  pill: "999px"
spacing:
  xs: "4px"
  sm: "8px"
  md: "12px"
  lg: "16px"
  xl: "20px"
components:
  button-primary:
    backgroundColor: "{colors.accent}"
    textColor: "#ffffff"
    rounded: "{rounded.md}"
    padding: "8px 13px"
  button-primary-hover:
    backgroundColor: "{colors.accent-strong}"
    textColor: "#ffffff"
  button-secondary:
    backgroundColor: "{colors.card}"
    textColor: "{colors.text}"
    rounded: "{rounded.md}"
    padding: "8px 13px"
  button-danger:
    backgroundColor: "{colors.card}"
    textColor: "{colors.crit}"
    rounded: "{rounded.md}"
    padding: "8px 13px"
  card:
    backgroundColor: "{colors.card}"
    textColor: "{colors.text}"
    rounded: "{rounded.xl}"
    padding: "16px"
  tile:
    backgroundColor: "{colors.card}"
    textColor: "{colors.text}"
    rounded: "{rounded.sm}"
    padding: "10px 12px"
  input:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    rounded: "{rounded.xs}"
    padding: "0.3rem 0.5rem"
  chip:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.accent-strong}"
    rounded: "{rounded.pill}"
    padding: "2px 10px"
  nav-link:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.muted}"
    rounded: "{rounded.sm}"
    padding: "6px 11px"
---

# Design System: Tokenomics Enterprise Console

> Extracted from the shipped SPA: `web/src/styles.css` (the one real stylesheet,
> CSP-clean, no inline styles) and `web/src/theme.ts` (the palette manifest the WCAG
> validator checks). **Colors are canonically hex sRGB** — that is the project's real
> source of truth (theme.ts + `web/test/palette_check.ts`); there is no OKLCH anywhere
> in the codebase. OKLCH equivalents appear in prose only as a derived reference for
> designers who want perceptual context; if they ever conflict with the hex, the hex
> wins.

## 1. Overview

**Creative North Star: "The Calm Operations Deck"**

This is a mission-control surface for people who move real money and real fleets — but
it refuses to feel like a trading terminal or a klaxon-filled NOC. The self-described
theme is *"'Aurora' dark theme: calm, enterprise-clear"* (`styles.css:1-4`): a deep
near-black canvas (`#0b0e14`) lifted by two faint radial aurora glows in the periwinkle
accent, panels floating on soft borders, and a single indigo accent that does the
pointing. Density is high — heatboards, spend cards, approvals queues, live streams all
share one screen — yet nothing shouts. Realtime motion is reserved for the few places
that are genuinely live (a pulsing "live" dot, a rollout rail filling), and every last
animation collapses to its final state under `prefers-reduced-motion`.

The palette is honest about state: one accent (indigo), three status hues (mint =
good, amber = caution, coral = critical), and a teal reserved exclusively for data-viz
marks so a chart never gets confused with a status. Numbers are always tabular
(`font-variant-numeric: tabular-nums`) so columns align and nothing jitters as values
tick — a small tell of the product's honesty: figures are meant to be read and
compared, not admired.

This system explicitly rejects the alarm-fatigue NOC (red everywhere, blinking
everything), the resource-hog dashboard that polls and churns, and any glossy
"trust-us" chrome that decorates instead of informs. The point is receipts, not
adjectives — the UI shows the formula, the diff, the derivation.

**Key Characteristics:**
- Deep aurora-dark canvas, one indigo accent, disciplined status hues.
- High information density read as calm, not busy.
- Tabular numerics everywhere; every figure traceable to a source.
- Motion only where something is truly live; full reduced-motion fallback.
- WCAG 2.2 AA enforced by a build-time validator over both themes.
- System font stack, no web fonts, strict CSP, zero network for styling.

## 2. Colors

A cool, restrained palette: aurora-dark neutrals, one indigo accent that carries all
"do this / go here" weight, and a tight status triad. Teal is fenced off for
visualization only.

### Primary
- **Aurora Indigo** (`#6d84fb`, ~`oklch(66% 0.17 268)`): the one accent. Primary
  buttons, active nav, links, focus, the brand mark gradient, approval accent stripes,
  deploy events. On dark surfaces the on-panel tone shifts to the lighter
  **Indigo-Strong** (`#8ba0ff`) for legibility (`theme.ts:32`). Light theme drops both
  to `#3a52d6` / `#2b3fb0` for contrast.

### Secondary — Status Triad
- **Signal Mint** (`#37c98f`, ~`oklch(75% 0.14 162)`): positive — healthy devices,
  approved co-signs, rollout-rail fill, live/online dots, upward deltas.
- **Caution Amber** (`#e8b24d`, ~`oklch(79% 0.12 78)`): warnings — stale data,
  version drift, freeze/stale banners, draft chips.
- **Critical Coral** (`#ee6f6f`, ~`oklch(68% 0.16 20)`): errors — halted rollouts,
  freeze state, danger actions, per-tile error badges.

### Tertiary — Visualization
- **Viz Teal** (`#3fc0a2`, ~`oklch(72% 0.11 172)`): reserved for data marks only —
  histogram bars, the multiplier event kind. Never used for status, so a chart bar is
  never mistaken for a health signal.

### Neutral
- **Void** (`#0b0e14`): the base page canvas, behind the aurora gradient.
- **Surface** (`#10141d`): the sticky header / raised chrome.
- **Card** (`#161b26`): the default panel/tile/drawer surface.
- **Card-2** (`#1b2233`): the nested/hover surface — one step up from Card.
- **Border** (`#232b3a`) / **Border-Soft** (`#1a2130`): dividers and panel edges;
  soft is for interior grids.
- **Text** (`#e9ecf3`) → **Text-2** (`#b7bfcf`) → **Muted** (`#8b94a8`): the
  three-step text ramp (primary / secondary / label-tertiary).

### Named Rules
**The One Accent Rule.** Indigo is the *only* accent. It marks the primary action,
the active location, and the live link — nothing decorative ever borrows it. If two
things on a screen are indigo, they are both "the thing to act on."

**The Teal-Is-Data Rule.** Viz Teal is forbidden as a status color. Green means good,
amber means caution, coral means critical; teal means "this is a measurement." A
reader must never have to ask whether a teal mark is healthy or just a bar.

**The Never-Color-Alone Rule.** Every state that uses color also carries a shape or a
label — halted rails get a text banner (`styles.css:1440-1451`), drift tiles get a ▲
badge (`styles.css:1480-1492`), status dots sit beside words. Color is redundant, never
load-bearing.

## 3. Typography

**Display / Body Font:** the native system stack — `-apple-system, BlinkMacSystemFont,
"Segoe UI", Roboto, sans-serif` (`styles.css:45`). One family across the whole app.
**Label/Mono Font:** `ui-monospace, SFMono-Regular, Menlo, monospace` for IDs,
timestamps, code, and raw JSON (`styles.css:59`).

**Character:** unshowy and operational. No web fonts (strict CSP, zero network); the
personality comes from weight, tight tracking on big numbers, and disciplined tabular
alignment — not from a typeface. The hierarchy leans on a heavy-ish 650–660 weight for
headings against a normal 400 body, and negative letter-spacing that tightens as text
gets larger.

### Hierarchy
- **Display** (660, `clamp(28px, 4vw, 38px)`, line-height 1, `-0.03em`): the hero
  stat figures — the multiplier, spend, big numbers (`styles.css:564-569`).
- **Headline** (660, `clamp(20px, 3vw, 26px)`, 1.1, `-0.02em`): page titles
  (`styles.css:453-458`).
- **Title** (650, 16px, `-0.01em`): the app name, section heads, card titles
  (`styles.css:95-98,119-123`).
- **Body** (400, 14px, line-height 1.55): all running text and table cells
  (`styles.css:45`).
- **Label / Eyebrow** (650, 10.5px, `0.12em`, UPPERCASE): section eyebrows, role
  pills, live badges — the small caps that organize dense panels
  (`styles.css:51-57`).
- **Mono** (400, 12px): device IDs, SHA hashes, timestamps, config JSON
  (`styles.css:58-60`).

### Named Rules
**The Tabular Rule.** Every number that can change or be compared uses
`font-variant-numeric: tabular-nums` (`.tnum`, `styles.css:48-50`). Columns of figures
must align and must not reflow as values tick — honesty you can feel.

**The System-Font Rule.** No web fonts, ever. The stylesheet makes zero network
requests; the type identity is the OS's own stack. Personality is earned through weight
and spacing, not downloads.

## 4. Elevation

Mostly **flat with tonal layering**, plus one restrained ambient shadow on the primary
card. Depth is conveyed by stepping up the surface tone (Void → Card → Card-2) and by
1px borders, not by heavy drop shadows. The one standing shadow is deliberately faint —
an inset top highlight plus a soft, far, low-opacity drop
(`--shadow: 0 1px 0 rgba(255,255,255,0.02) inset, 0 8px 30px -18px rgba(0,0,0,0.7)`,
`styles.css:34`). Interactive lift is state-driven: a heat tile rises 2px and gains a
shadow only on hover (`styles.css:776-781`); the primary button carries a colored glow
(`0 6px 18px -8px var(--accent)`) so the call-to-action feels pressable.

### Shadow Vocabulary
- **Card Ambient** (`0 1px 0 rgba(255,255,255,0.02) inset, 0 8px 30px -18px rgba(0,0,0,0.7)`):
  the resting elevation of primary cards — barely-there separation from the canvas.
- **Hover Lift** (`0 10px 22px -12px rgba(0,0,0,0.6)` + `translateY(-2px)`): tiles and
  interactive elements on hover only.
- **Accent Glow** (`0 6px 18px -8px var(--accent)`): primary buttons and the brand
  mark — color-tinted, signals "act here."

### Named Rules
**The Flat-At-Rest Rule.** Surfaces are flat at rest; separation comes from tone and
1px borders. Shadow is a *response to state* (hover, primary action), never ambient
decoration. If it looks lifted, the user should be able to interact with it.

## 5. Components

### Buttons
- **Shape:** softly rounded, 9px radius (`{rounded.md}`, `styles.css:230`).
- **Primary:** indigo gradient fill, white text, colored glow, `8px 13px` padding,
  600 weight (`styles.css:249-254`). Hover brightens to Indigo-Strong; active nudges
  down 1px (`styles.css:242-244`).
- **Secondary (default `.btn`):** Card background, 1px border, text color; hover steps
  to Card-2 and lightens the border (`styles.css:224-241`).
- **Danger:** transparent with a coral border+text; hover fills coral-weak
  (`styles.css:258-265`). **Quiet:** borderless muted text for tertiary actions
  (`styles.css:266-273`).

### Chips / Pills
- **Style:** pill (999px) with a tinted-weak background and a matching accent/status
  text color at 1px border (`styles.css:289-303`, `.role-pill` `:188-198`).
- **Variants:** role pills (mint, uppercase), scope chips (indigo-tinted, mono),
  retry/coalescing status chips, draft chips (amber). Selected/active nav uses the
  accent-weak fill (`styles.css:152-155`).

### Cards / Containers
- **Corner Style:** 16px (`{rounded.xl}`) for primary cards (`styles.css:527`); 8px
  for tiles/panels.
- **Background:** Card (`#161b26`); the hero stat card adds a top-fading accent-weak
  gradient (`styles.css:554-557`).
- **Shadow Strategy:** Card Ambient at rest (see Elevation); no hover lift on static
  cards.
- **Border:** 1px `--border`. **Internal Padding:** 16px (`{spacing.lg}`).

### Inputs / Fields
- **Style:** darkest surface (`--bg`) inset, 1px border, small 4–6px radius; mono for
  raw-JSON editors (`styles.css:403-406`).
- **Focus:** editor tabs shift their underline to the accent
  (`styles.css:398-399`); text fields rely on the browser focus ring over the inset.
- **Disabled:** 0.45 opacity + not-allowed cursor (`styles.css:245-248`).

### Navigation
- **Style:** horizontal top nav, muted 550-weight links at 13px, 8px radius; hover
  fills Card-2, the current page fills accent-weak with full-strength text
  (`styles.css:135-155`). Capability-gated: nav items appear only if the principal's
  role holds the cap (`shell.tsx:64-82`). Collapses gaps under 720px
  (`styles.css:215-222`).

### Signature Components
The console's distinctive, custom-built patterns (no charting library, all
hand-rolled, CSP-clean):

- **Fleet Heatboard** (`fleet.tsx:181-398`, `home.tsx:357-424`): a viridis-ramped grid
  of device tiles, one per dev, colored by a metric; virtualized above ~200 tiles via
  `content-visibility` + IntersectionObserver (`styles.css:1175-1181`). Tiles show a
  mono metric + id, drift ▲ badges, error count badges, and a hover lift. The signature
  screen.
- **Fleet Health Ring** (`home.tsx:235-299`): an SVG donut of online/stale/revoked
  segments with a centered count (`styles.css:592-651`).
- **Approvals Queue / Four-Eyes Cosign** (`home.tsx:428-527`, `deploy.tsx:317-377`): a
  card list with an accent left-stripe that turns mint on approve / muted on decline;
  a "4-EYES" pill marks fleet-wide items; self-approval is disabled
  (`styles.css:857-968`).
- **Live Activity Stream** (`home.tsx:610-641`): a scrolling SSE-fed feed, each event
  color-keyed by kind via a left rail (deploy=indigo, approve=mint, mult=teal,
  alert=coral, revoke=muted) with a blinking "LIVE" badge and events/min counter
  (`styles.css:1054-1158`).
- **Rollout Rails** (`rollout.tsx:77-137`): live progress bars per rollout, mint fill
  that animates `inline-size`; a halted rail turns coral and grows a text+freeze banner
  — never color alone (`styles.css:1417-1453`).
- **Delta Arc** (`configs.tsx:418-428`): an SVG before→after arc that sweeps on mount
  and renders final-state instantly under reduced motion — the creative cue for a
  multiplier change (`styles.css:1511-1514`).
- **Config Diff** (`configs.tsx:377-494`): a structured grouped diff with add/remove/
  change op-icons, per-dev delta pills, and the server's *verbatim* formula printed at
  the bottom (`styles.css:412-420`) — receipts, not claims.
- **Skeleton Loaders** (`styles.css:1494-1508`): shimmer placeholders that preserve
  layout (not a bare spinner); shimmer freezes under reduced motion.

## 6. Do's and Don'ts

### Do:
- **Do** keep indigo as the only accent — one action-color, used sparingly, so "indigo
  = act here" stays true (The One Accent Rule).
- **Do** reserve Viz Teal for data marks and use the mint/amber/coral triad for status
  (The Teal-Is-Data Rule).
- **Do** pair every color-coded state with a shape or label — banners on halts, ▲ on
  drift, dots beside words (The Never-Color-Alone Rule).
- **Do** use `tabular-nums` on every figure that ticks or is compared, so columns align
  and nothing jitters (The Tabular Rule).
- **Do** keep surfaces flat at rest; earn depth with tone steps (Void → Card → Card-2)
  and 1px borders, and let shadow respond to state only (The Flat-At-Rest Rule).
- **Do** ship every animation with a `prefers-reduced-motion` final-state fallback
  (`styles.css:1520-1530`).
- **Do** print the receipt — show the formula, the diff, the derivation — beside any
  number (Config Diff renders the server's verbatim formula).
- **Do** keep it CSP-clean: one stylesheet, no inline styles, no web fonts, no network.

### Don't:
- **Don't** turn the console into an alarm-fatigue NOC — no red everywhere, no blinking
  everything. Coral is for genuine critical state only.
- **Don't** poll or churn for liveness; realtime comes from the single SSE stream, and
  the SPA probes on focus/visibility, not a timer ("no polling waste",
  `docs/enterprise-vision.md:62`).
- **Don't** show a number a human could hand-type or that the UI can't trace to a
  source. If it can't be derived honestly, surface the gap (unpriced models,
  low-confidence multipliers) — never fabricate.
- **Don't** let color be the only signal for any state (WCAG 1.4.1).
- **Don't** borrow the accent for decoration, or teal for status — it breaks the color
  contract readers rely on.
- **Don't** add a charting library or web fonts; signature viz is hand-rolled SVG and
  the type identity is the OS stack, on purpose.
- **Don't** use physical `left`/`right` in layout — use logical properties
  (`inline-size`, `margin-inline`, `inset-inline`) so the console mirrors under
  `dir=rtl` (`styles.css:1388-1392`).

## 7. Signature: the Platonic Context Bar & What-if Simulator (endgame)

The taste-defining hero of the redesign (route `/simulator`, `web/src/views/simulator.tsx`,
styles under the `/* === endgame: simulator/instrument === */` marker in
`web/src/styles.css`). Language = **instrument / observatory**: calm at rest, deep on
demand. The bar is the one memorable object; everything around it stays quiet.

### 7.1 The Section Ramp (data-viz color, not chrome)
The bar's weighted sections carry a **stable per-section hue** drawn from an analogous,
luminance-stepped ramp through the viz-teal family — legitimate under **The Teal-Is-Data
Rule** (these are measurement marks, never status). It is deliberately **not a rainbow**:
each token steps luminance/hue by a small amount so sections are distinguishable yet read
as one harmonious family, `--sim-3` being the canonical viz teal (`#3fc0a2`).

- Tokens `--sim-1 … --sim-6` (dark) + a light-theme override block (dark hues that clear
  ≥3:1 on the white card). Used **only as graphic fills / an 8px section dot** — never as
  body text — so the looser WCAG graphic floor (3:1) applies, with generous headroom.
- `--sim-track` = the emptied/saved rail (a quiet neutral); `--sim-reach` = the veil over
  the opt↔proven uncertainty band.

### 7.2 The numeric-readout (instrument) treatment
The personality lives in the figures. The hero multiplier is a large, tight, tabular
readout — `clamp(34–52px)`, weight 660, `letter-spacing:-0.035em`, `.tnum` — with a muted
`×` prefix; supporting instruments (`Savings`, `Effective-efficiency E=q/R`, `Runway`) sit
beside it as smaller tabular readouts with uppercase micro-labels — a **car dash, not boxed
KPI tiles**. Numbers **roll** to their new value (easeOutCubic, `useRoll`) on every
re-flow; under `prefers-reduced-motion` they snap to the final state.

### 7.3 New component base classes
- **`.sim-bar` / `.sim-cell` / `.sim-track` / `.sim-seg-{solid,reach,saved}`** — the bar.
  Each section cell width ∝ its weight; within it three left-to-right segments read the
  opt/real/proven **band** honestly: `solid` = always-consumed (optimistic remaining),
  `reach` = the opt↔proven uncertainty (same hue, veiled + a diagonal hatch so it is
  distinguished by **texture**, not tint alone — Never-Color-Alone), `saved` = guaranteed
  saved (track). A 1px tick marks the realistic edge. Re-flow animates via a CSS
  `inline-size` transition (like the rollout rail), so the global reduced-motion rule
  neutralizes it for free.
- **`.sim-divider`** — a draggable weight boundary (`role="separator"`, pointer-drag +
  arrow-key, `aria-valuenow`), renormalizing via `normalizeWeights`.
- **`.sim-vitals` / `.sim-hero` / `.sim-instrument`** — the instrument cluster.
- **`.sim-chip`** — a draggable recommendation card (native HTML5 DnD + a keyboard/click
  arm→apply path; never mouse-only). **`.sim-applied-pill`** — a removable applied mark;
  `[data-suppressed]` strikes through a non-compounding routing lever.
- **`.sim-preview`** — the amber **projection** pill (see honesty).

### 7.4 Honesty (the projection creed)
The simulator is explicitly a **projection**, never measured fleet data — nothing is read
from the server. The permanent `projection` pill says so, and the **opt/real/proven bands
ARE the honesty** (the floor you can bank vs. the reach you might get). Non-compounding
routing levers (`overlapPairs`, mirroring `catalog.go` IncompatibleWith) are **suppressed**
before evaluation and struck through, so the projection never multiplies two ×3-ish routing
levers into a fabricated ×6 — it keeps only the stronger, and says so.

### 7.5 Budget note
Section-ramp tokens + the bar/instrument rules add ~1.4 KB gz to the entry stylesheet. The
simulator's *view* is code-split (its own JS chunk, off the initial-route budget), but
`styles.css` ships whole in the first paint — so its CSS is on the `spa_first_paint` cap.
The redesign should revisit that cap or adopt per-route CSS splitting as more signature
surfaces land (esbuild's built-in CSS splitting duplicates here, so it needs a
manifest + link-injection loader — a build-side follow-up).
