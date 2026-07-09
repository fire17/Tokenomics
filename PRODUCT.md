# Product

> Authored from repo truth for the enterprise revamp. Personas + capabilities are
> grounded in shipped code (`internal/server/auth.go`, `routes.go`, `web/src/**`).
> Claims drawn only from the design docs (`docs/**`, which predate the code and
> self-label "FUTURE PHASE") are tagged **ASSUMED**. No user interview was
> available; strategic inferences are tagged **ASSUMED** as well.

## Register

product

## Users

Tokenomics has two products sharing one engine: a **free developer CLI/TUI** and an
**enterprise control plane** (`tokenomicsd` + admin SPA). The revamp targets the
enterprise plane, whose users are defined precisely by the shipped RBAC model
(`internal/server/auth.go:13-58`) plus the mTLS agent plane. Six admin-plane roles
and one fleet-member role:

- **Owner** — the org's root operator (bootstrapped once via `--bootstrap-owner`,
  `cmd/tokenomicsd/main.go:66,115-130`). Holds every capability (`auth.go:47`).
  Context: stands up the deployment, mints the first admins, owns break-glass and
  the four-eyes escalation of last resort. Job: govern the whole control plane and
  never be the single point of failure — the four-eyes rules mean even Owner can't
  unilaterally push fleet-wide.

- **Fleet Admin** (`Admin` role, `auth.go:48-52`) — the primary daily operator.
  Reads the whole fleet, authors and deploys configs, sets the org default,
  publishes releases, freezes, approves, reads audit, manages consent, messages
  devs. Cannot manage other admins (that's Owner-only). Context: sits in the SPA all
  day watching the heatboard, spend, and compliance; ships policy changes and
  responds to drift. Job: standardize good token economics across the fleet and keep
  savings climbing without breaking anyone's workflow.

- **Team Admin** (`TeamAdmin`, `auth.go:53`, team-scoped via `CanTarget`
  `auth.go:99-126`) — a delegated admin bounded to their own team(s). Reads fleet,
  writes configs, deploys, messages devs — but **only** against `team:<id>` targets;
  a fleet-wide `*` target is never authorized by team membership (`auth.go:106-108`).
  Context: a division or squad lead in a large org. Job: run their slice
  autonomously without the blast radius of a global operator.

- **Approver** (`auth.go:54`, team-scoped) — the second set of eyes. Reads fleet,
  reads releases, and **approves** — no config write, no deploy. Context: a security
  lead, staff engineer, or manager who co-signs risky changes. Job: be the distinct
  second signer that turns a pending fleet-wide mutation into an executed one
  (`Principal.Sub` distinctness enforced, `auth.go:77-78`).

- **Auditor** (`auth.go:55-56`) — read-only compliance. Reads fleet, reads the
  hash-chained audit log, reads releases. Explicitly carved **out** of skill content
  (`CapReadSkillContent`) and dev messaging (`CapMessageDev`); chat bodies are
  filtered from them on thread read (`routes.go:147-148`). Context: internal
  audit, security review, or an external assessor. Job: verify what happened and
  prove the record wasn't tampered with — without gaining access to devs' private
  skill blobs or conversations.

- **Viewer** (`auth.go:57`) — read-only fleet visibility, no audit, no config, no
  chat. Context: an exec, a finance stakeholder, an interested onlooker. Job: see
  the state of the fleet and the savings story at a glance.

- **Dev / Fleet member** (the mTLS agent plane, `routes.go:70-102`) — the engineer
  whose machine runs `tokenomics` headless. Not an SPA user. Enrolls a device
  (`POST /v1/enroll`), pulls signed desired-state (`GET /v1/desired`), reports
  telemetry (`POST /v1/report`), self-serves consent (`POST /v1/consent`), and reads
  admin messages (`GET /v1/inbox`). Context: heads-down in their coding harness;
  updates must be quiet, atomic, and never interrupt work (`docs/enterprise-vision.md:30`,
  **ASSUMED** — vision-doc goal). Job: get a better, cheaper token setup applied for
  them automatically, on their own consent terms, at zero workflow cost.

## Product Purpose

**Tokenomics diagnoses and maximizes the token economics of AI coding harnesses —
and structurally cannot show a savings number it made up.** The free CLI rates a
single developer's setup (usage, cost, savings %, a 0–100 / A–F optimization rating,
and a compounding multiplier) and walks them up a recommendations catalog toward a
better score (`README.md:30-32`).

The enterprise control plane lifts that same value from one machine to a whole
fleet. An org operator authors a policy once, deploys it to every consenting device
headlessly, watches compliance and spend converge in real time, and governs the
whole thing under audit-grade controls (four-eyes on fleet-wide actions, a
hash-chained audit log, mTLS device identity, AES-GCM messages at rest). The core
loop is **author config → preview the multiplier delta → deploy (four-eyes if
fleet-wide) → devices pull signed desired-state → they report back → watch the
heatboard, approvals queue, and live activity stream → drill into any device →
message the dev if needed** (routes + SPA views, all shipped).

Success looks like: every consenting developer in an org running a
governance-approved, measurably-better token setup, applied without a single
interrupted workflow, with a number the buyer trusts because *they can't make it
lie* (`README.md:35-36`).

The public honesty stance is the product's spine, not marketing: the savings % is
derived at exactly one code site (`CatalogEntry.SavingsPercent()`) and can never be
hand-typed; claim-honesty is enforced as a build invariant, and no secret-shaped
string may ever appear in any output (`README.md:40-49,63-64`; CLAUDE.md hard rule
8, VAL-SAFETY-001).

## Brand Personality

**Three words: Honest. Calm. Governed.**

- **Honest above all.** The whole pitch is *"not 'trust our savings number' — it's
  'you can't make our savings number lie'"* (`README.md:35-36`). Voice register:
  "receipts over adjectives" (`README.md:391`), "claim honesty enforced as a code
  invariant, not a promise" (`README.md:63-64`). Every number on screen traces to a
  derivation, a formula, or a server field — the config diff even renders the
  server's verbatim formula (`configs.tsx:420`), and unpriced models are surfaced as
  such rather than faked.

- **Calm, enterprise-clear.** The shipped SPA theme calls itself exactly that:
  *"'Aurora' dark theme: calm, enterprise-clear"* (`web/src/styles.css:1-4`). Dense
  operational data presented without noise or alarm-fatigue; realtime where it
  matters, quiet everywhere else.

- **Governed, never reckless.** Power is real but never unilateral. Fleet-wide
  deploys, freezes, org-default changes, and `*` assignments all require a distinct
  second signer (`auth.go:106-108`, `routes.go:44-45,117-127`). The product's tone
  toward its own operators is "we will stop you from making an unreviewed
  irreversible mistake."

- **Minimal-footprint, non-disruptive.** ASSUMED (vision doc): "very, very minimal
  performance overhead," "no wasteful processing," "never a resource hog on the dev
  machine," updates "quiet, atomic, self-updating with safe rollback"
  (`docs/enterprise-vision.md:30,61-62`, `docs/enterprise-admin-spa-vision.md:33`).
  Partly shipped: self-update with sha256 atomic swap exists (CLAUDE.md §8, GAP-004);
  the SPA probes health on focus/visibility rather than polling
  (`web/src/app.tsx`, no polling timer).

Aesthetic ambition (ASSUMED, vision doc): "state-of-the-art," "incredibly creative,"
"forward-thinking" while staying "lazy, efficient, smooth, realtime, strategic"
(`docs/enterprise-vision.md:60-62`). The user's own words push toward richness, not
sterility: "super rich, modern, and feel like state of the art CLI"
(`initial_user_vision.md:1`).

## Anti-references

- **Not a dashboard that interrupts.** Updates must never force a mid-task restart or
  break a developer's flow (`docs/enterprise-vision.md:30`, ASSUMED). The console
  itself must not alarm-fatigue the operator.
- **Not a resource hog / not chatty-polling.** No wasteful background processes; no
  poll-loop churn — "realtime where it matters without polling waste"
  (`docs/enterprise-vision.md:62`, ASSUMED). The shipped SPA honors this (no polling
  timer; single SSE stream feeds all live views).
- **Not an unbounded telemetry catch-all.** Telemetry is opt-in, enumerated, and
  revocable — never "all tokenomics info" loosely scooped
  (`docs/enterprise-vision.md:26,78`; PRINCIPLES #18). Cost is derived server-side
  and the raw consented field is never returned (`routes.go:95`).
- **Not a tool that trains on / leaks personal-account data.** Personal-account usage
  for enterprise work must be monitored and gated, not silently harvested
  (`initial_user_vision.md:1`, `docs/enterprise-vision.md:50`, ASSUMED).
- **Not a number you can hand-type.** The single most important anti-pattern: any
  headline metric that a human could edit into a lie. Savings is derived at one site
  and guarded by a build invariant (`README.md:40-49`).
- **Not "trust us" marketing.** No adjective-led savings claims; no glossy
  unverifiable multipliers. Once benchmarking lands, "estimated" becomes "measured"
  (`docs/benchmarking-vision.md:17`, ASSUMED).
- **Not a leaky console.** No secret-shaped string (`sk-ant-`/`sk-proj-`/JWT/PEM) may
  appear in any output surface (CLAUDE.md rule 8, VAL-SAFETY-001).

## Design Principles

Strategic principles distilled from `docs/design/PRINCIPLES.md`, the RBAC/four-eyes
code, and the README's honesty doctrine.

1. **Practice what you preach.** A product that maximizes token economics must itself
   be economical — cheapest capable model, never pay twice, never idle capacity.
   "Every last token is a cost of time or money" (`docs/design/PRINCIPLES.md:5-7`).

2. **Show the receipt, never the claim.** Every number traces to a derivation the
   user can inspect — a formula, a diff, a server field. If it can't be shown
   honestly, surface the gap (unpriced models, low-confidence multipliers) rather
   than fabricate (`README.md:40-49,63-64`).

3. **Governance is a feature, not a friction.** Irreversible, fleet-wide power always
   needs a distinct second signer. The UI should make co-signing feel like
   confidence, not bureaucracy (`auth.go:106-108`, `routes.go:44-45`).

4. **Consent and least-privilege by default.** Telemetry is opt-in and enumerated;
   roles see exactly what their capability grants and nothing more; the Auditor's
   carve-outs are honored in the UI, not just the API (`auth.go:55-56`,
   `routes.go:147-148`, PRINCIPLES #18).

5. **One value, every surface.** CLI, headless, SPA, and dev-agent all render the
   same engine truth — no surface invents its own numbers. One shared core, no
   duplication (`docs/design/PRINCIPLES.md:22`; CLAUDE.md §3 "one value, two
   frontends").

6. **Calm under density.** Fleet-scale data must read as clear, not busy. Realtime
   where it matters, quiet elsewhere; motion earns its place and always yields to
   `prefers-reduced-motion` (`styles.css:1-4,1520-1523`).

7. **Forward-tolerant, versioned everything.** Unknown kinds/versions log-and-ack,
   never reject; every schema is migratable (`docs/design/PRINCIPLES.md:33`; CLAUDE.md
   rule 8 forward-tolerance).

## Accessibility & Inclusion

Shipped and verified in the SPA (not aspirational):

- **WCAG 2.2 AA contrast, both themes.** A build-time validator
  (`web/test/palette_check.ts`) asserts body/label text ≥ 4.5:1 and graphic/UI marks
  ≥ 3:1 against their backgrounds, over **both** dark and light palettes, and fails
  the build on a violation. `web/src/theme.ts` is the single source it checks
  (`theme.ts:1-9`).
- **Light + dark themes** via `prefers-color-scheme`, token values mirrored between
  `theme.ts` and `styles.css:1535-1564`.
- **Reduced motion** honored globally — every animation/transition renders in its
  final state under `prefers-reduced-motion: reduce` (`styles.css:1520-1530`),
  including the delta arc, rollout rail fills, and skeleton shimmer.
- **Screen-reader live regions** — polite + assertive `aria-live` regions in the
  shell (`shell.tsx:193,196`; `.sr-only` at `styles.css:1395`).
- **Keyboard focus management** — modal focus trap (`web/src/a11y.ts`,
  `useFocusTrap`).
- **RTL / bidi** — a runtime `dir` toggle (`shell.tsx:34-36,84-93`); layout uses CSS
  logical properties (`inline-size`, `margin-inline`, `inset-inline`) so it mirrors
  under `dir=rtl` (`styles.css:1388-1392`).
- **Never color alone** — halted rollouts, drift badges, and status use shape/label +
  color, not color as the only signal (`styles.css:1440,1480`).
- **i18n-ready (not yet multilingual).** Every string routes through a `t()` seam and
  all number/date/money formatting uses `Intl.*` (no format library), but only one
  catalog (`en`) ships today; `setCatalog()` is the swap seam for a future locale
  (`web/src/i18n.ts:405-407`). ASSUMED gap: no second locale pack exists yet
  (verified — only `en` present).
