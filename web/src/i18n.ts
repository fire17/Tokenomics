// i18n + Intl formatting (VAL-UI-007/008).
//
// All user-facing copy is rendered through `t(key, params)` against a
// lazy-swappable per-locale catalog; the `en` catalog ships in the initial
// bundle and is the fallback for any missing key. Swapping the active catalog
// (setCatalog) changes rendered copy without a rebuild — the swap-and-observe
// evidence for VAL-UI-007.
//
// All number/date/currency formatting goes through the platform `Intl.*`
// APIs (NumberFormat/DateTimeFormat) — NO money/date/format library ships in
// the bundle (VAL-UI-008). These helpers are the single seam every view calls,
// so a bundle scan for a formatting dependency stays empty.

export type Catalog = Record<string, string>;

// The `en` base catalog — the ONLY catalog in the initial bundle. Additional
// locales are lazy-loaded and merged over this via setCatalog (missing keys
// always fall back to en, never render a raw key to a user).
export const en: Catalog = {
  // nav / shell
  'nav.home': 'Home',
  'nav.simulator': 'Simulator',
  'nav.fleet': 'Fleet',
  'nav.usage': 'Usage',
  'nav.configs': 'Configs',
  'nav.deploy': 'Deploy',
  'nav.suggestions': 'Suggestions',
  'nav.enroll': 'Enroll',
  'nav.audit': 'Audit',
  'nav.approvals': 'Approvals',
  'nav.rollout': 'Rollout',
  'nav.teams': 'Teams',
  // simulator (/simulator hero — the Platonic Context Bar + what-if projection)
  'sim.claim.proven': 'proven',
  'sim.claim.realistic': 'realistic',
  'sim.claim.optimistic': 'optimistic',
  // rollout / versions
  'rollout.title': 'Staged rollout',
  'rollout.versions': 'Version inventory',
  'rollout.pct': '{pct} rolled out',
  'rollout.halted': 'ROLLOUT HALTED',
  'rollout.drift_badge': 'drift',
  // a11y live
  'live.rollout': 'Rollout {pct}',
  'live.staleness': 'Connection {state}',
  'live.freeze': 'Fleet freeze engaged',
  // browser floor
  'browser.unsupported.title': 'Unsupported browser',
  'browser.unsupported.body': 'This admin console needs a current browser. Please upgrade to a recent Chrome, Edge, Firefox, or Safari.',
  // loading
  'loading.tiles': 'Loading fleet…',

  // common (shared components: LoadError, ConfirmDialog)
  'common.load_error': 'Could not load this data.',
  'common.retry': 'Retry',
  'common.confirm': 'Confirm',
  'common.cancel': 'Cancel',

  // approvals (unified four-eyes inbox)
  'approvals.expired_note': 'Approval expired — re-initiate the operation.',
  'approvals.expires': 'expires {when}',
  'approvals.four_eyes': '4-eyes',
  'approvals.needs_other': 'You requested this — a distinct admin must co-sign.',
  'approvals.self': 'A distinct approver is required — you cannot co-sign your own request.',

  // break-glass emergency access
  'breakglass.confirm-body': 'This mints an emergency admin session and is audited. Continue only if SSO is unavailable.',
  'breakglass.confirm-title': 'Use emergency break-glass access?',
  'breakglass.error': 'break-glass failed: {status}',
  'breakglass.failed': 'Break-glass authentication failed.',
  'breakglass.help': 'Emergency access when SSO is unavailable. Single-use; every attempt is audited.',
  'breakglass.offline': 'Break-glass failed (offline?).',
  'breakglass.open': 'Emergency access (break-glass)',
  'breakglass.placeholder': 'Break-glass credential',
  'breakglass.submit': 'Use break-glass',
  'breakglass.submitting': 'Authenticating…',
  'breakglass.unconfigured': 'Break-glass is not configured on this server.',
  'breakglass.used': 'This break-glass credential was already used.',

  'error.boundary-body': 'This view hit an unexpected error. Reload to recover — your session is unaffected.',
  'error.boundary-title': 'Something went wrong',
  'error.reload': 'Reload',

  // ---- app-wide view copy (VAL-UI-007 full-app i18n sweep) --------------------
  // audit
  'audit.unavailable': 'Could not load the audit log. Retry in a moment.',
  // configs
  'configs.cleardefault-failed': 'Could not queue clearing the org default — try again.',
  'configs.cosign-failed': 'Co-sign failed — try again.',
  'configs.delete-failed': 'Delete failed — try again.',
  'configs.rollback-failed': 'Rollback failed — try again.',
  'configs.save-failed': 'Save failed — check the policy and retry.',
  'configs.setdefault-failed': 'Could not queue the org-default change — try again.',
  'configs.rollback-confirm-title': 'Roll back to this revision?',
  'configs.self-approval': 'A distinct approver is required — you cannot co-sign your own request (server-enforced).',
  'configs.set-default-confirm-title': 'Set org default?',
  // deploy
  // detail
  'detail.action-failed': 'action failed: {status}',
  'detail.consent-revoked': 'Revoked consent scope: {scope}.',
  'detail.offboard-confirm-title': 'Offboard this device?',
  'detail.offboard-done': 'Device offboarded — certificates revoked.',
  // enroll
  'enroll.copied': 'Copied ✓',
  'enroll.shown_once': 'Shown once — copy it now. It is not stored anywhere.',
  // fleet
  'fleet.drawer.detailsLink': 'details',
  'fleet.drawer.skillsLink': 'skills',
  // teams management (VAL-SPA-TEAMS-UI-001)
  // home
  'home.all-caught-up': 'All caught up — no approvals awaiting your co-sign.',
  'home.apply-errors': '{count} apply errors',
  'home.approvals-queue': 'Approvals queue',
  'home.approver-required': 'Approver capability required to co-sign four-eyes operations.',
  'home.attn-apply-errors-sub': 'Recommendations failed to apply',
  'home.attn-apply-errors-title': '{count} apply errors',
  'home.attn-await-sub': 'The overview populates once the fleet reports',
  'home.attn-await-title': 'Awaiting fleet summary',
  'home.attn-clear-sub': 'No drift, apply errors, or stale devices',
  'home.attn-clear-title': 'All clear',
  'home.attn-drift-sub': 'Applied config ≠ desired rev',
  'home.attn-drift-title': '{count} devices drifted',
  'home.attn-frozen-sub': 'Emergency kill-switch is active',
  'home.attn-frozen-title': 'Fleet is frozen',
  'home.attn-revoked-sub': 'Certificates rotated / deprovisioned',
  'home.attn-revoked-title': '{count} devices revoked',
  'home.attn-stale-sub': 'No telemetry report in > 24h',
  'home.attn-stale-title': '{count} devices stale',
  'home.awaiting-fleet-data': 'awaiting fleet data',
  'home.board-empty': 'No devices reporting yet — enroll a device to light up the board.',
  'home.co-sign': '✓ Co-sign',
  'home.co-signed-cleared': '✓ Co-signed · four-eyes cleared',
  'home.decline': '✕ Decline',
  'home.declined': '✕ Declined',
  'home.device-count-one': '{count} device',
  'home.device-count-other': '{count} devices',
  'home.devices-weighted': '{count} devices weighted',
  'home.events-per-min': '{count} events/min',
  'home.fleet-health': 'Fleet health',
  'home.fleet-heatboard': 'Fleet heatboard',
  'home.fleet-overview': 'Fleet overview',
  'home.fleet-spend-30d': 'Fleet spend · 30d',
  'home.four-eyes': 'Four-eyes',
  'home.greeting-afternoon': 'Good afternoon',
  'home.greeting-evening': 'Good evening',
  'home.greeting-morning': 'Good morning',
  'home.legend-online': 'Online',
  'home.legend-revoked': 'Revoked',
  'home.legend-stale': 'Stale',
  'home.live': 'Live',
  'home.loading': 'Loading fleet data…',
  'home.approvals-loading': 'Loading approvals…',
  'home.board-loading': 'Loading devices…',
  'home.heatboard-aria': 'Fleet heatboard, {shown} of {total} devices',
  'home.spend-loading': 'Loading spend…',
  'home.spend-unavailable': 'Spend data unavailable right now.',
  'home.four-eyes-note': 'A distinct admin must co-sign — you cannot approve your own request.',
  'home.manage-configs': 'Manage configs',
  'home.n-drifted': '{count} drifted',
  'home.never-synced': 'never synced',
  'home.no-live-events': 'No live events yet — device patches will stream here.',
  'home.on-latest-rev': '{count} on latest rev',
  'home.online': 'online',
  'home.open-fleet': 'Open fleet',
  'home.open-full-heatboard': 'Open full heatboard →',
  'home.paused': 'Paused',
  'home.pct-online': '{pct}% online',
  'home.pending-four-eyes': 'pending · four-eyes',
  'home.policy-compliance': 'Policy compliance',
  'home.ramp-high': 'high',
  'home.ramp-low': 'low',
  'home.requested-by': 'Requested by',
  'home.review-approvals': 'Review approvals',
  'home.showing-of-streaming': 'Showing {shown} of {total} · streaming live',
  'home.stream-paused': 'Stream paused',
  'home.streaming-sse': 'Streaming · SSE',
  'home.tab-activity': 'Live activity',
  'home.tab-attention': 'Needs attention',
  'home.token-weighted-aggregate': 'token-weighted aggregate',
  'home.tokenomics-multiplier': 'Tokenomics multiplier',
  'home.tokens-server-derived': 'tokens · server-derived',
  'home.usage-consent-required': 'usage consent required',
  'home.viridis-token-weighted': 'viridis · token-weighted ×',
  // shell
  'shell.menu': 'Menu',
  'shell.toggle_dir': 'Toggle text direction (LTR/RTL)',
  'shell.offline_tip': 'Server unreachable — writes are blocked while offline',
  'shell.sign_out': 'Sign out',
  'shell.banner_freeze': 'FLEET FROZEN — emergency kill-switch active',
  'shell.banner_stale': 'Server unreachable — showing cached data read-only · {label}',
  'shell.chip_retry': 'live paused, retrying… ({secs}s)',
  'shell.chip_coalescing': 'coalescing updates',
  'shell.freeze': 'Freeze fleet',
  'shell.freeze_tip': 'Initiate the emergency fleet freeze (four-eyes)',
  'shell.freeze_queued': 'freeze queued for approval',
  'shell.freeze_status': 'freeze: {status}',
  'shell.freeze_failed': 'freeze failed (offline?)',
  'shell.freeze_confirm_title': 'Freeze the fleet?',
  'shell.freeze_confirm_body': 'Queues an emergency fleet-wide freeze for four-eyes approval (default 1h TTL). A distinct approver must co-sign.',
  'login.title': 'Tokenomics Admin',
  'login.subtitle': "Sign in with your organization's identity provider.",
  'login.sso': 'Sign in with SSO',
  // skills
  // suggestions
  'suggestions.unavailable': 'Suggestion queue unavailable.',
  // usage
};

let active: Catalog = en;

/** addCatalog merges a lazy view's catalog FRAGMENT into the base `en` catalog
 *  (board #15). A view's strings live with the view's chunk instead of on every
 *  first paint; the fragment is merged at chunk-eval, before the view renders.
 *  t() resolves active[key] ?? en[key], so extending `en` is enough — an active
 *  per-locale catalog keeps precedence and no key ever renders raw. */
export function addCatalog(fragment: Catalog): void {
  Object.assign(en, fragment);
}

/** setCatalog swaps the active catalog (lazy per-locale load). Keys absent from
 * the new catalog fall back to `en` — a user never sees a raw key. Passing `en`
 * (or null) restores the base catalog. */
export function setCatalog(cat: Catalog | null): void {
  active = cat ? { ...en, ...cat } : en;
}

/** activeCatalog is exported for evidence/diagnostics only. */
export function activeCatalog(): Catalog {
  return active;
}

/** t renders a localized string for `key`, interpolating `{name}` params. An
 * unknown key falls back to the en catalog, then to the key itself (so a
 * missing string is loud in dev but never throws). */
export function t(key: string, params?: Record<string, string | number>): string {
  const template = active[key] ?? en[key] ?? key;
  if (!params) return template;
  return template.replace(/\{(\w+)\}/g, (_m, name) => {
    const v = params[name];
    return v === undefined ? `{${name}}` : String(v);
  });
}

// ---- Intl.* formatting seam (VAL-UI-008) -------------------------------------

// The active BCP-47 locale for Intl formatting. Defaults to the platform locale
// when available; overridable for RTL / locale-swap evidence.
let locale = typeof navigator !== 'undefined' && navigator.language ? navigator.language : 'en-US';

export function setLocale(loc: string): void {
  locale = loc;
}

export function currentLocale(): string {
  return locale;
}

/** fmtNumber formats an integer/decimal via Intl.NumberFormat (no format lib). */
export function fmtNumber(n: number, opts?: Intl.NumberFormatOptions): string {
  return new Intl.NumberFormat(locale, opts).format(n);
}

/** fmtPercent formats a 0..100 percentage value. Input is the percent number
 * (e.g. 42 → "42%"), NOT a 0..1 ratio. */
export function fmtPercent(pct: number, fractionDigits = 0): string {
  return new Intl.NumberFormat(locale, {
    style: 'percent',
    minimumFractionDigits: fractionDigits,
    maximumFractionDigits: fractionDigits,
  }).format(pct / 100);
}

/** fmtCurrency formats a money amount via Intl.NumberFormat (no money lib). */
export function fmtCurrency(amount: number, currency = 'USD'): string {
  return new Intl.NumberFormat(locale, { style: 'currency', currency }).format(amount);
}

/** fmtDate formats an ISO/epoch instant via Intl.DateTimeFormat (no date lib). */
export function fmtDate(value: string | number | Date, opts?: Intl.DateTimeFormatOptions): string {
  const d = value instanceof Date ? value : new Date(value);
  if (isNaN(d.getTime())) return '—';
  return new Intl.DateTimeFormat(locale, opts ?? { dateStyle: 'medium', timeStyle: 'short' }).format(d);
}
