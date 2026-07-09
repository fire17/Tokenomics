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
  'nav.fleet': 'Fleet',
  'nav.usage': 'Usage',
  'nav.configs': 'Configs',
  'nav.deploy': 'Deploy',
  'nav.suggestions': 'Suggestions',
  'nav.enroll': 'Enroll',
  'nav.audit': 'Audit',
  'nav.approvals': 'Approvals',
  'nav.rollout': 'Rollout',
  // rollout / versions
  'rollout.title': 'Staged rollout',
  'rollout.versions': 'Version inventory',
  'rollout.total': '{count} devices',
  'rollout.progression': 'Progression',
  'rollout.stage': 'Stage {n}',
  'rollout.pct': '{pct} rolled out',
  'rollout.halted': 'ROLLOUT HALTED',
  'rollout.halt_reason': 'Reason: {reason}',
  'rollout.freeze_prompt': 'Freeze the fleet to stop further rollout',
  'rollout.drift_count': '{count} devices drifted',
  'rollout.pending_overlay': '{count} pending update',
  'rollout.drift_badge': 'drift',
  'rollout.no_rollout': 'No active rollout',
  'rollout.rail_label': 'Rollout progress',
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
  'approvals.action_failed': '{action} failed: {status}',
  'approvals.action_failed_offline': '{action} failed (offline?).',
  'approvals.approve': 'Co-sign',
  'approvals.empty': 'No pending approvals.',
  'approvals.expired': 'expired',
  'approvals.expired_note': 'Approval expired — re-initiate the operation.',
  'approvals.expires': 'expires {when}',
  'approvals.forbidden': 'Your role does not include approver access.',
  'approvals.heading': 'Pending approvals',
  'approvals.loading': 'Loading approvals…',
  'approvals.reject': 'Refuse',
  'approvals.self': 'A distinct approver is required — you cannot co-sign your own request.',
  'approvals.target': 'target {target} · requested by',
  'approvals.title': 'Approvals',
  'approvals.you': ' (you)',

  // break-glass emergency access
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

  // ---- app-wide view copy (VAL-UI-007 full-app i18n sweep) --------------------
  // audit
  'audit.chain_broken': 'chain BROKEN at #{at}',
  'audit.chain_intact': 'chain intact ✓',
  'audit.col_action': 'Action',
  'audit.col_actor': 'Actor',
  'audit.col_role': 'Role',
  'audit.col_seq': '#',
  'audit.col_target': 'Target',
  'audit.col_when': 'When',
  'audit.entries': '({total} entries)',
  'audit.export': 'Export JSON ({count})',
  'audit.filter_action': 'Filter action…',
  'audit.filter_actor': 'Filter actor…',
  'audit.filter_from': 'From date',
  'audit.filter_to': 'To date',
  'audit.forbidden': 'Your role does not include audit access (read_audit).',
  'audit.no_match': 'No entries match the current filter.',
  'audit.load_more': 'Load more',
  'audit.loading': 'Loading…',
  'audit.log': 'Audit log',
  'audit.title': 'Audit',
  'audit.unavailable': 'Audit log unavailable.',
  'audit.verify_chain': 'Verify chain',
  'audit.verify_failed': 'verify failed',
  // configs
  'configs.and-more': '…and {count} more',
  'configs.array-summary': '{count} item(s) — edit in Raw JSON',
  'configs.assign-title': 'Org default assignment',
  'configs.choose-rev': '— choose a config rev —',
  'configs.clear-default': 'Clear default',
  'configs.co-sign': 'Co-sign',
  'configs.computing': 'Computing preview…',
  'configs.delete': 'Delete',
  'configs.devices-affected': 'device(s) affected',
  'configs.draft': 'draft',
  'configs.edit': 'Edit',
  'configs.edit-to-preview': 'Edit the policy to preview its impact.',
  'configs.empty': 'No configs yet — author one in the editor.',
  'configs.initiated-by': '· initiated by',
  'configs.lint-invalid': 'Policy invalid — fix to preview:',
  'configs.named-configs': 'Named configs',
  'configs.no-changes': 'No policy changes.',
  'configs.object-summary': 'object — edit in Raw JSON',
  'configs.pending-approvals': 'Pending four-eyes approvals',
  'configs.per-device-impact': 'Per-device impact',
  'configs.rollback': 'Rollback',
  'configs.rollback-confirm-body': 'Re-assign rev {rev} ({name}) as the org default and re-issue every device with a re-signed desired state. The rev chain is not altered.',
  'configs.rollback-confirm-title': 'Roll back to this revision?',
  'configs.rollback-title': 'Re-assign this prior revision as the org default (re-signed, audited)',
  'configs.save': 'Save config',
  'configs.schema-unavailable': 'Schema unavailable — use the Raw JSON tab.',
  'configs.self-approval': 'A distinct approver is required — you cannot co-sign your own request (server-enforced).',
  'configs.set-default': 'Set as org default',
  'configs.set-default-confirm-body': 'This promotes the selected config revision to the fleet-wide org default. It requires a distinct approver to co-sign (four-eyes).',
  'configs.set-default-confirm-title': 'Set org default?',
  'configs.clear-default-confirm-body': 'This clears the fleet-wide org default. It requires a distinct approver to co-sign (four-eyes).',
  'configs.clear-default-confirm-title': 'Clear org default?',
  'configs.tab-form': 'Form',
  'configs.tab-raw': 'Raw JSON',
  'configs.title': 'Configs',
  'configs.unsaved': '● unsaved edits',
  'configs.unsaved-guard': 'You have unsaved config edits. Discard them and leave?',
  // deploy
  'deploy.approvals.actionFailed': '{action} failed: {status}',
  'deploy.approvals.actionFailedOffline': '{action} failed (offline?).',
  'deploy.approvals.approve': 'Approve',
  'deploy.approvals.cosignTitle': 'Co-sign this fleet-wide change',
  'deploy.approvals.distinctRequired': 'four-eyes: a distinct approver is required (server-enforced).',
  'deploy.approvals.empty': 'No pending fleet-wide requests.',
  'deploy.approvals.reject': 'Reject',
  'deploy.approvals.target': 'target {target} · requested by',
  'deploy.approvals.title': 'Pending approvals',
  'deploy.approvals.you': ' (you)',
  'deploy.assign.allDevices': 'All devices (fleet-wide — four-eyes)',
  'deploy.assign.cadence': 'Cadence (how often)',
  'deploy.assign.chooseConfigRev': '— choose config rev —',
  'deploy.assign.chooseDevice': '— choose device —',
  'deploy.assign.configRevision': 'Config revision',
  'deploy.assign.created': 'Assignment created.',
  'deploy.assign.deployMode': 'Deploy mode',
  'deploy.assign.device': 'Device',
  'deploy.assign.disabledTitle': 'Deploy controls are disabled (fleet frozen or offline)',
  'deploy.assign.failed': 'Assign failed: {reason}',
  'deploy.assign.failedOffline': 'Assign failed (offline?).',
  'deploy.assign.modeManual': 'Manual (deploy on demand)',
  'deploy.assign.modePeriodic': 'Periodic (server-fired on a cadence)',
  'deploy.assign.oneDevice': 'One device',
  'deploy.assign.queued': 'Fleet-wide assignment queued — a distinct admin must approve (four-eyes).',
  'deploy.assign.submitAll': 'Assign to all (request approval)',
  'deploy.assign.submitDevice': 'Assign to device',
  'deploy.assign.target': 'Target',
  'deploy.assign.title': 'Assign a configuration',
  'deploy.assign.windowLegend': 'Deploy window (quiet hours — WHEN a run may fire)',
  'deploy.forbidden': 'Your role does not include deploy access.',
  'deploy.heading': 'Deploy',
  'deploy.loading': 'Loading deploy surface…',
  'deploy.history.colBy': 'By',
  'deploy.history.colConfigRev': 'Config rev',
  'deploy.history.colMode': 'Mode',
  'deploy.history.colTarget': 'Target',
  'deploy.history.colWhen': 'When',
  'deploy.history.empty': 'No deploys yet.',
  'deploy.history.title': 'Deploy history',
  'deploy.list.colCadence': 'Cadence',
  'deploy.list.colConfigRev': 'Config rev',
  'deploy.list.colMode': 'Mode',
  'deploy.list.colNextRun': 'Next run',
  'deploy.list.colState': 'State',
  'deploy.list.colTarget': 'Target',
  'deploy.list.colWindow': 'Window',
  'deploy.list.delete': 'Delete',
  'deploy.list.deploy': 'Deploy',
  'deploy.list.deployDisabledTitle': 'Deploy disabled (fleet frozen or offline)',
  'deploy.list.deployFailed': 'deploy failed: {status}',
  'deploy.list.deployFailedOffline': 'deploy failed (offline?).',
  'deploy.list.deployNowTitle': 'Deploy this assignment now',
  'deploy.list.deployed': 'Deployed.',
  'deploy.list.empty': 'No assignments yet.',
  'deploy.list.pendingBlocked': 'Assignment is pending approval — deploy blocked until approved.',
  'deploy.list.title': 'Assignments',
  'deploy.surfaceUnavailable': 'Deploy surface unavailable.',
  // detail
  'detail.agent-version': 'Agent version',
  'detail.arch': 'Arch',
  'detail.as-of': 'As of',
  'detail.back-fleet': '← Fleet',
  'detail.chat-empty': 'No messages yet.',
  'detail.chat-load-failed': 'Could not load the conversation.',
  'detail.chat-loading': 'Loading messages…',
  'detail.chat-placeholder': 'Message this device…',
  'detail.chat-redacted': 'Message bodies are hidden for your role.',
  'detail.chat-send': 'Send',
  'detail.chat-send-failed': 'Message could not be sent.',
  'detail.chat-sending': 'Sending…',
  'detail.chat-title': 'Message device',
  'detail.cli-version': 'CLI version',
  'detail.action-failed': 'action failed: {status}',
  'detail.action-failed-offline': 'action failed (offline?).',
  'detail.compliance': 'Compliance',
  'detail.compliance-empty': 'No apply/reconcile report for this device yet.',
  'detail.consent-confirm-body': 'Force a revoke of the {scope} scope for {dev}. This runs the two-phase purge and cannot be undone by an admin (the device must re-grant).',
  'detail.consent-confirm-title': 'Revoke consent scope?',
  'detail.consent-revoke': 'Revoke scope',
  'detail.consent-revoke-title': 'Revoke the {scope} consent scope for this device',
  'detail.consent-revoked': 'Revoked consent scope: {scope}.',
  'detail.consent': 'consent:',
  'detail.content-not-granted': '· content scope not granted',
  'detail.converged': 'converged',
  'detail.cost': 'Cost',
  'detail.device': 'Device',
  'detail.go-version': 'Go version',
  'detail.harness-empty': 'No harness inventory (inventory consent required).',
  'detail.harnesses': 'Harnesses',
  'detail.inventory-only': 'inventory only',
  'detail.loading-device': 'Loading device…',
  'detail.loading-skills': 'Loading skills…',
  'detail.no': 'no',
  'detail.no-skills': 'No skills reported.',
  'detail.not-converged': 'not converged',
  'detail.offboard': 'Offboard device',
  'detail.offboard-confirm-body': 'Revoke every certificate for {dev}, purge its friend edges/blocks, and mark it revoked. The device can no longer connect until re-enrolled.',
  'detail.offboard-confirm-title': 'Offboard this device?',
  'detail.offboard-done': 'Device offboarded — certificates revoked.',
  'detail.offboard-title': 'Revoke this device (denylist certs + purge relations)',
  'detail.observed': 'Observed',
  'detail.os': 'OS',
  'detail.pending-restart': '(pending restart)',
  'detail.schema': 'schema',
  'detail.skills': 'Skills',
  'detail.skills-list-gated': 'Skill list not granted for this device.',
  'detail.system-harness': 'System & harness',
  'detail.th-auth': 'Auth',
  'detail.th-compliant': 'Compliant',
  'detail.th-content': 'Content',
  'detail.th-cost': 'Cost',
  'detail.th-detected': 'Detected',
  'detail.th-harness': 'Harness',
  'detail.th-hash': 'Hash',
  'detail.th-input': 'Input',
  'detail.th-model': 'Model',
  'detail.th-name': 'Name',
  'detail.th-output': 'Output',
  'detail.th-plan': 'Plan',
  'detail.th-present': 'Present',
  'detail.th-recommendation': 'Recommendation',
  'detail.th-state': 'State',
  'detail.th-total': 'Total',
  'detail.th-version': 'Version',
  'detail.tool-version': 'Tool version',
  'detail.total-tokens': 'Total tokens',
  'detail.usage-cost': 'Usage & cost',
  'detail.usage-none': 'No usage reported yet.',
  'detail.usage-not-granted': 'Usage telemetry not granted for this device.',
  'detail.view': 'view',
  'detail.yes': 'yes',
  // enroll
  'enroll.col_created': 'Created',
  'enroll.copied': 'Copied ✓',
  'enroll.copy': 'Copy',
  'enroll.col_created_by': 'Created by',
  'enroll.col_expires': 'Expires',
  'enroll.col_note': 'Note',
  'enroll.expires': 'Expires',
  'enroll.gated': 'Ask an owner/admin to manage enrollment tokens.',
  'enroll.install_cmd': 'Install command',
  'enroll.loading': 'Loading…',
  'enroll.mint': 'Mint enrollment token',
  'enroll.none_pending': 'No pending enrollment tokens.',
  'enroll.pending_title': 'Pending tokens',
  'enroll.revoke': 'Revoke',
  'enroll.revoke_confirm_body': 'This token can no longer be used to enroll a device. This cannot be undone.',
  'enroll.revoke_confirm_title': 'Revoke enrollment token?',
  'enroll.revoke_failed': 'revoke failed: {status}',
  'enroll.revoking': 'revoking…',
  'enroll.shown_once': 'Shown once — copy it now. It is not stored anywhere.',
  'enroll.title': 'Device enrollment',
  'enroll.token': 'Token',
  // fleet
  'fleet.drawer.activeRecs': 'Active recs',
  'fleet.drawer.appliedRev': 'Applied rev',
  'fleet.drawer.applyErrors': 'Apply errors',
  'fleet.drawer.build': 'Build',
  'fleet.drawer.cli': 'CLI',
  'fleet.drawer.consent': 'Consent',
  'fleet.drawer.converged': 'converged',
  'fleet.drawer.desiredRev': 'Desired rev',
  'fleet.drawer.detailsLink': 'details',
  'fleet.drawer.drift': 'Drift',
  'fleet.drawer.driftValue': 'DRIFT — applied ≠ desired',
  'fleet.drawer.lastReport': 'Last report',
  'fleet.drawer.lastSynced': 'Last synced',
  'fleet.drawer.multiplier': 'Multiplier',
  'fleet.drawer.skillsLink': 'skills',
  'fleet.drawer.status': 'Status',
  'fleet.drawer.version': 'Version',
  'fleet.empty.askAdmin': 'Ask an owner/admin to mint an enrollment token.',
  'fleet.empty.body': 'Enroll your first device to light up the heatboard. Mint a single-use enrollment token and run the install command on the device.',
  'fleet.empty.createToken': 'Create enrollment token',
  'fleet.empty.expires': 'Expires',
  'fleet.empty.installCmd': 'Install command',
  'fleet.empty.shownOnce': 'Shown once — copy it now. It is not stored anywhere.',
  'fleet.empty.title': 'No devices enrolled yet',
  'fleet.empty.token': 'Token',
  'fleet.hero.devsWeighted': '{count} devs · token-weighted',
  'fleet.hero.noData': 'no fleet data',
  'fleet.kpi.applyErrors': 'apply errors',
  'fleet.kpi.drift': 'drift',
  'fleet.kpi.freeze': 'freeze',
  'fleet.kpi.freezeOff': 'off',
  'fleet.kpi.frozen': 'FROZEN',
  'fleet.kpi.onLatest': 'on latest',
  'fleet.kpi.online': 'online',
  'fleet.kpi.pendingRollout': 'pending rollout',
  'fleet.kpi.revoked': 'revoked',
  'fleet.kpi.stale': 'stale',
  'fleet.loadMore': 'Load more devices',
  'fleet.tile.consentOff': 'telemetry off / consent revoked — no fresh data',
  'fleet.tile.driftBadge': '▲ drift',
  'fleet.tile.pendingConsent': 'awaiting consent',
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
  'shell.toggle_dir': 'Toggle text direction (LTR/RTL)',
  // skills
  'skills.col_harness': 'Harness',
  'skills.col_hash': 'Hash',
  'skills.col_name': 'Name',
  'skills.col_seen': 'Seen',
  'skills.dev': '· {devId}',
  'skills.loading': 'Loading…',
  'skills.none_visible': 'No skills visible (device may not share its skill list).',
  'skills.opened_in': 'opened in {ms}ms ({source})',
  'skills.sha256': 'sha256 {sha}',
  'skills.title': 'Skills',
  'skills.toggle_raw': 'raw',
  'skills.toggle_rendered': 'rendered',
  // suggestions
  'suggestions.accept': 'Accept',
  'suggestions.accept_confirm_body': 'Accepting writes a config draft from this suggestion (audited).',
  'suggestions.accept_confirm_title': 'Accept this suggestion?',
  'suggestions.accepted': 'Accepted — draft written (audited).',
  'suggestions.loading': 'Loading suggestions…',
  'suggestions.action_failed': '{action} failed: {status}',
  'suggestions.action_failed_offline': '{action} failed (offline?).',
  'suggestions.forbidden': 'Your role does not include config-write access.',
  'suggestions.none_pending': 'No pending suggestions.',
  'suggestions.pending_count': '({count} pending)',
  'suggestions.reject': 'Reject',
  'suggestions.rejected': 'Rejected (audited).',
  'suggestions.review': 'Suggestion review',
  'suggestions.title': 'Suggestions',
  'suggestions.unavailable': 'Suggestion queue unavailable.',
  // usage
  'usage.by-model': 'By model',
  'usage.by-model-empty': 'No usage reported by any consenting device.',
  'usage.consumers-empty': 'No per-device usage available.',
  'usage.derived-cost': 'derived cost',
  'usage.loading': 'Loading roll-up…',
  'usage.loading-short': 'Loading…',
  'usage.reported-window': 'reported window',
  'usage.th-agent': 'Agent',
  'usage.th-cli': 'CLI',
  'usage.th-cost': 'Cost',
  'usage.th-device': 'Device',
  'usage.th-devices': 'Devices',
  'usage.th-input': 'Input',
  'usage.th-model': 'Model',
  'usage.th-output': 'Output',
  'usage.th-tokens': 'Tokens',
  'usage.th-total': 'Total',
  'usage.title': 'Fleet usage & cost',
  'usage.top-consumers': 'Top consumers',
  'usage.total-tokens': 'total tokens',
  'usage.version-drift': 'Version drift',
};

let active: Catalog = en;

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
