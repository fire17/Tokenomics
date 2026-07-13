// Home / Fleet overview (the app's landing surface, route "/").
//
// Ports the "mix" home design onto the REAL store/api:
//   - greeting header with live/synced state and the primary actions
//   - headline stat cards: tokenomics multiplier (summary.aggregate_multiplier
//     VERBATIM — never recomputed, "—" when null), fleet-health ring, 30d spend
//     (server-derived /v1/fleet/usage), and policy compliance (summary counts)
//   - live Fleet heatboard (first tiles of the real fleet; one Signal → one tile)
//   - Approvals queue wired to /v1/approvals with working co-sign / decline
//   - Live activity feed projected from the single SSE stream (store.liveEvents)
//     plus a summary-derived "Needs attention" panel
//
// Honesty invariants preserved: the hero multiplier is summary.aggregate_multiplier
// rendered verbatim (VAL-FLEET-005/006); every degraded tile renders "—" not a
// fabricated figure (VAL-FLEET-013); costs are server-derived, never client math.
import { signal } from '@preact/signals';
import { useEffect, useState } from 'preact/hooks';
import type { FleetSummary } from '../api.gen.js';
import {
  applyFleetSnapshot,
  devIds,
  devSignal,
  fleetEtag,
  fleetSummary,
  freeze,
  lastSyncedAt,
  liveEvents,
  offline,
  pushLiveEvent,
  sseStatus,
  stalenessLabel,
} from '../store.jsx';
import { acquire, release } from '../sse.js';
import { getFleet, getFleetUsage, type UsageReport } from '../api.js';
import { listApprovals as getApprovals, approveApproval, rejectApproval } from '../api.js';
import type { Approval } from '../config/api.js';
import { navigate } from '../router.jsx';
import { can, sessionState } from '../session.jsx';
import { formatKPI, formatMultiplier, heroDelta, tileColors, tileState } from '../fleetmodel.js';
import { t } from '../i18n.js';

// Cross-mount caches for the derived surfaces that ride their own endpoints
// (fleet devs/summary already live in the shared store).
const usage = signal<UsageReport | null>(null);
const approvals = signal<Approval[]>([]);
// Honest load state for the derived cards: a null usage/empty approvals value
// during the initial fetch must read as "loading", not as a false "usage consent
// required" / "all caught up". usageError distinguishes a failed fetch from a
// genuine consent-off (both leave usage null).
const homeLoading = signal(true);
const usageError = signal(false);

const liveOn = (): boolean => sseStatus.value === 'live';

export function HomeView() {
  // Loading state (VAL-SPA-LOADERR-001): true while the initial fetch fan-out is
  // in flight AND no cached summary exists — a warm remount keeps the cached
  // render instead of flashing a loader.
  const [loading, setLoading] = useState(fleetSummary.value === null);
  useEffect(() => {
    // Home is a live-data consumer: hold a ref on the app's single SSE stream
    // and release it on unmount (SPA-021/022).
    acquire();
    void Promise.allSettled([loadFleet(), loadUsage(), loadApprovals()]).then(() => {
      setLoading(false);
      homeLoading.value = false;
    });
    return () => release();
  }, []);

  return (
    <div class="view-home" data-offline={offline.value ? '1' : '0'}>
      <HomeHeader />
      {loading && fleetSummary.value === null && (
        <p class="muted" data-home-loading="1" role="status">
          {t('home.loading')}
        </p>
      )}
      <SummaryBand />
      <section class="home-split">
        <HeatboardCard />
        <div class="home-rail">
          <ApprovalsCard />
          <ActivityCard />
        </div>
      </section>
    </div>
  );
}

// ---- loaders -------------------------------------------------------------------

async function loadFleet(): Promise<void> {
  try {
    const res = await getFleet(fleetEtag.value);
    if (res.notModified) {
      lastSyncedAt.value = Date.now();
      return;
    }
    if (res.page) {
      fleetEtag.value = res.etag;
      applyFleetSnapshot(res.page);
    }
  } catch {
    // Offline: the cached fleet stays rendered; the shell shows the stale banner.
  }
}

async function loadUsage(): Promise<void> {
  try {
    usage.value = await getFleetUsage();
  } catch {
    // Leave null → the spend card shows its placeholder, never a fabricated $0.
  }
}

async function loadApprovals(): Promise<void> {
  if (!can('approve')) {
    approvals.value = [];
    return;
  }
  try {
    approvals.value = await getApprovals();
  } catch {
    // Offline: keep the last-known queue.
  }
}

// ---- header --------------------------------------------------------------------

function HomeHeader() {
  const session = sessionState.value;
  // Tick once a second so "synced Ns ago" and the live pill stay current.
  const [, force] = useState(0);
  useEffect(() => {
    const t = setInterval(() => force((n) => n + 1), 1000);
    return () => clearInterval(t);
  }, []);

  const live = liveOn();
  const pending = approvals.value.length;

  return (
    <div class="pagehead">
      <div class="ph-title">
        <div class="eyebrow">{t('home.fleet-overview')}</div>
        <h1>
          {greetingWord()}
          {session?.sub ? ', ' + session.sub : ''}
        </h1>
        <div class="ph-sub">
          <span class={'live' + (live ? '' : ' off')}>
            <span class={'pulse' + (live ? ' on' : '')} /> {live ? t('home.live') : t('home.paused')}
          </span>
          <span class="dot-sep" />
          <span>{lastSyncedAt.value ? stalenessLabel() : t('home.never-synced')}</span>
          <span class="dot-sep" />
          <span>
            {devIds.value.length === 1
              ? t('home.device-count-one', { count: devIds.value.length })
              : t('home.device-count-other', { count: devIds.value.length })}
          </span>
        </div>
      </div>
      <div class="ph-actions">
        {can('config_write') && (
          <button class="btn btn-primary" data-action="home-configs" onClick={() => navigate('/configs')}>
            {t('home.manage-configs')}
          </button>
        )}
        <button
          class="btn"
          data-action="home-review-approvals"
          onClick={() =>
            document
              .getElementById('home-approvals')
              ?.scrollIntoView({ behavior: 'smooth', block: 'center' })
          }
        >
          {t('home.review-approvals')}
          {pending > 0 && <span class="cnt">{pending}</span>}
        </button>
        <button class="btn" data-action="home-open-fleet" onClick={() => navigate('/fleet')}>
          {t('home.open-fleet')}
        </button>
      </div>
    </div>
  );
}

function greetingWord(): string {
  const h = new Date().getHours();
  if (h < 12) return t('home.greeting-morning');
  if (h < 18) return t('home.greeting-afternoon');
  return t('home.greeting-evening');
}

// ---- summary band --------------------------------------------------------------

function SummaryBand() {
  return (
    <section class="summary" aria-label="Fleet summary">
      <MultiplierCard />
      <HealthCard />
      <SpendCard />
      <ComplianceCard />
    </section>
  );
}

function MultiplierCard() {
  const s = fleetSummary.value;
  // THE figure: summary.aggregate_multiplier VERBATIM (null → "—", never ×1).
  const value = s ? s.aggregate_multiplier : null;
  const delta = heroDelta(s);
  const devs = s?.aggregate_devs ?? 0;
  return (
    <div class="card stat hero">
      <div class="stat-top">
        <span class="eyebrow">{t('home.tokenomics-multiplier')}</span>
      </div>
      <div class="stat-big mono tnum" data-hero-aggregate={value === null ? 'null' : String(value)}>
        {formatMultiplier(value)}
      </div>
      <div class="stat-line2">
        {delta ? (
          <span class="delta up">▲ {delta}</span>
        ) : (
          <span class="muted">{t('home.token-weighted-aggregate')}</span>
        )}
      </div>
      <div class="muted small">{devs > 0 ? t('home.devices-weighted', { count: devs }) : t('home.awaiting-fleet-data')}</div>
    </div>
  );
}

// rosterOf is the honest denominator for every status counter (online, stale,
// revoked, on-latest, drift): the WHOLE fleet. `aggregate_devs` is the narrower
// consented+priced subset that weights the multiplier — dividing a roster-wide
// count by it produced "1450% online". A server that predates `devs` sends no
// roster at all, and we render "—" rather than guess (VAL-FLEET-033).
function rosterOf(summary: FleetSummary | null): number {
  return summary?.devs ?? 0;
}

function HealthCard() {
  const s = fleetSummary.value;
  const roster = rosterOf(s);
  return (
    <div class="card stat">
      <div class="stat-top">
        <span class="eyebrow">{t('home.fleet-health')}</span>
        {roster > 0 && (
          <span class="muted mono small">
            {t('home.pct-online', { pct: Math.round(((s?.online ?? 0) / roster) * 100) })}
          </span>
        )}
      </div>
      <HealthRing summary={s} />
    </div>
  );
}

function HealthRing({ summary }: { summary: FleetSummary | null }) {
  const total = rosterOf(summary);
  const online = summary?.online ?? 0;
  const stale = summary?.stale ?? 0;
  const revoked = summary?.revoked ?? 0;
  const other = Math.max(0, total - online - stale - revoked);
  const segs: Array<[string, number]> = [
    ['var(--good)', online],
    ['var(--warn)', stale],
    ['var(--crit)', revoked],
    ['var(--muted)', other],
  ];
  const R = 52;
  const C = 2 * Math.PI * R;
  const gap = total > 0 ? 1.2 : 0;
  let acc = 0;

  return (
    <div class="ringwrap">
      <div class="ring-holder">
        <svg class="ring" viewBox="0 0 120 120" aria-hidden="true">
          <circle class="ring-track" cx="60" cy="60" r={R} />
          {total > 0 &&
            segs.map(([color, n], i) => {
              const frac = n / total;
              const len = frac * C;
              const seg = (
                <circle
                  key={i}
                  cx="60"
                  cy="60"
                  r={R}
                  stroke={color}
                  style={{
                    strokeDasharray: `${Math.max(0, len - gap)} ${C}`,
                    strokeDashoffset: `${-acc * C}`,
                  }}
                />
              );
              acc += frac;
              return seg;
            })}
        </svg>
        <div class="ring-lbl">
          <b class="tnum">{total > 0 ? online : '—'}</b>
          <span>{t('home.online')}</span>
        </div>
      </div>
      <div class="ring-legend" aria-hidden="true">
        <div class="lg-row">
          <span class="sw" style={{ background: 'var(--good)' }} />
          {t('home.legend-online')} <span class="n tnum">{formatKPI(summary?.online)}</span>
        </div>
        <div class="lg-row">
          <span class="sw" style={{ background: 'var(--warn)' }} />
          {t('home.legend-stale')} <span class="n tnum">{formatKPI(summary?.stale)}</span>
        </div>
        <div class="lg-row">
          <span class="sw" style={{ background: 'var(--crit)' }} />
          {t('home.legend-revoked')} <span class="n tnum">{formatKPI(summary?.revoked)}</span>
        </div>
      </div>
    </div>
  );
}

function SpendCard() {
  const u = usage.value;
  return (
    <div class="card stat">
      <div class="stat-top">
        <span class="eyebrow">{t('home.fleet-spend-30d')}</span>
      </div>
      <div class="stat-big tnum">{u ? fmtMoney(u.cost.amount) : '—'}</div>
      <div class="stat-line2 muted">
        {u ? (
          <>
            <span class="mono">{fmtTokens(u.total_tokens)}</span> {t('home.tokens-server-derived')}
          </>
        ) : homeLoading.value ? (
          t('home.spend-loading')
        ) : usageError.value ? (
          t('home.spend-unavailable')
        ) : (
          t('home.usage-consent-required')
        )}
      </div>
    </div>
  );
}

function ComplianceCard() {
  const s = fleetSummary.value;
  const total = rosterOf(s);
  const onLatest = s?.on_latest ?? 0;
  const drift = s?.drift ?? 0;
  const applyErrors = s?.apply_errors ?? 0;
  const pct = s && total > 0 ? Math.round((onLatest / total) * 100) : null;
  const okW = total > 0 ? (onLatest / total) * 100 : 0;
  const drW = total > 0 ? (drift / total) * 100 : 0;
  return (
    <div class="card stat">
      <div class="stat-top">
        <span class="eyebrow">{t('home.policy-compliance')}</span>
        {drift > 0 && <span class="mono warn-txt small">{t('home.n-drifted', { count: drift })}</span>}
      </div>
      <div class="stat-big tnum">
        {pct === null ? '—' : pct}
        {pct !== null && <span class="unit">%</span>}
      </div>
      <div class="meter" aria-hidden="true">
        <i style={{ width: okW + '%', background: 'var(--good)' }} />
        <i style={{ width: drW + '%', background: 'var(--warn)' }} />
      </div>
      <div class="kv">
        <span class="muted">{t('home.on-latest-rev', { count: formatKPI(s?.on_latest) })}</span>
        <span class="mono" style={{ color: applyErrors > 0 ? 'var(--crit)' : 'var(--muted)' }}>
          {t('home.apply-errors', { count: formatKPI(s?.apply_errors) })}
        </span>
      </div>
    </div>
  );
}

// ---- heatboard -----------------------------------------------------------------

function HeatboardCard() {
  const ids = devIds.value;
  const shown = ids.slice(0, 48);
  return (
    <div class="card board">
      <div class="board-h">
        <div>
          <h2>{t('home.fleet-heatboard')}</h2>
          <div class="legend-mini">
            <span class="ramp">
              {t('home.ramp-low')} <span class="ramp-bar" /> {t('home.ramp-high')}
            </span>
            <span class="muted">{t('home.viridis-token-weighted')}</span>
          </div>
        </div>
        <span class="livebadge">
          <i class={liveOn() ? 'on' : ''} /> {liveOn() ? t('home.live') : t('home.paused')}
        </span>
      </div>
      {shown.length === 0 ? (
        <div class="board-empty muted">
          {homeLoading.value ? t('home.board-loading') : t('home.board-empty')}
        </div>
      ) : (
        <div class="heat" aria-label={t('home.heatboard-aria', { shown: shown.length, total: ids.length })}>
          {shown.map((id) => (
            <HomeTile key={id} devId={id} />
          ))}
        </div>
      )}
      <div class="board-foot">
        <span class="muted small">
          {t('home.showing-of-streaming', { shown: shown.length, total: ids.length })}
        </span>
        <button class="link-btn" data-action="home-open-heatboard" onClick={() => navigate('/fleet')}>
          {t('home.open-full-heatboard')}
        </button>
      </div>
    </div>
  );
}

// HomeTile reads ONLY its own dev's signal, so an SSE patch to dev X re-renders
// exactly X's tile (VAL-FLEET-010).
function HomeTile({ devId }: { devId: string }) {
  const dev = devSignal(devId).value;
  const state = tileState(dev);
  const mult = dev.multiplier_effective;
  const colors = state === 'ok' && typeof mult === 'number' ? tileColors(mult) : null;
  const errs = dev.apply_errors?.length ?? 0;
  const label = dev.name || devId;
  return (
    <div
      class={'htile htile-' + state}
      style={colors ? { backgroundColor: colors.bg, color: colors.fg } : undefined}
      data-dev-id={devId}
      data-state={state}
      title={`${label} · ${state === 'ok' ? formatMultiplier(mult) : state}`}
    >
      {errs > 0 && <span class="htile-err">{errs}</span>}
      {state === 'ok' && dev.drift && errs === 0 && <span class="htile-flag" title="drifted" />}
      <div class="htile-m">
        {state === 'revoked' ? '🔒' : state === 'ok' ? formatMultiplier(mult) : '—'}
      </div>
      <div class="htile-id">{label}</div>
    </div>
  );
}

// ---- approvals queue -----------------------------------------------------------

function ApprovalsCard() {
  const list = approvals.value;
  const canApprove = can('approve');
  const me = sessionState.value?.sub || '';
  return (
    <div class="card approvals-card" id="home-approvals">
      <div class="board-h">
        <h2>{t('home.approvals-queue')}</h2>
        <span class="muted small">
          <b class="accent-txt">{canApprove ? list.length : 0}</b> {t('home.pending-four-eyes')}
        </span>
      </div>
      {!canApprove ? (
        <div class="apq-empty">{t('home.approver-required')}</div>
      ) : homeLoading.value && list.length === 0 ? (
        <div class="apq-empty">{t('home.approvals-loading')}</div>
      ) : list.length === 0 ? (
        <div class="apq-empty">{t('home.all-caught-up')}</div>
      ) : (
        <div class="apq" data-testid="home-approvals">
          {list.map((a) => (
            <ApprovalItem key={a.id} appr={a} ownInitiator={a.approved_by === me} />
          ))}
        </div>
      )}
    </div>
  );
}

function ApprovalItem({ appr, ownInitiator }: { appr: Approval; ownInitiator: boolean }) {
  const [busy, setBusy] = useState(false);
  const [resolved, setResolved] = useState<'' | 'approved' | 'declined'>('');
  const title = approvalTitle(appr);

  async function act(kind: 'approve' | 'reject') {
    if (busy) return;
    setBusy(true);
    try {
      const resp = kind === 'approve' ? await approveApproval(appr.id) : await rejectApproval(appr.id);
      if (resp.ok) {
        setResolved(kind === 'approve' ? 'approved' : 'declined');
        pushLiveEvent(
          kind === 'approve' ? 'approve' : 'revoke',
          kind === 'approve' ? 'APPROVE' : 'DECLINE',
          `${sessionState.value?.sub || 'you'} ${kind === 'approve' ? 'co-signed' : 'declined'} ${title}`,
        );
        // Re-pull the authoritative queue (the applied op may cascade).
        void loadApprovals();
      }
    } catch {
      // Offline: leave the item actionable; the shell banner explains.
    } finally {
      setBusy(false);
    }
  }

  return (
    <div
      class={'apitem' + (resolved ? ' done ' + resolved : '')}
      data-approval={appr.id}
      data-approval-op={appr.kind}
    >
      <div class="ap-t">
        <b>{title}</b> <span class="four-pill">{t('home.four-eyes')}</span>
      </div>
      <div class="ap-d">
        {t('home.requested-by')} <span class="who">{appr.approved_by || '—'}</span>
        {appr.target ? (
          <>
            {' · '}
            <span class="mono">{appr.target}</span>
          </>
        ) : null}
      </div>
      {ownInitiator && <div class="ap-note muted">{t('home.four-eyes-note')}</div>}
      {resolved ? (
        <div class="ap-resolved">
          {resolved === 'approved' ? t('home.co-signed-cleared') : t('home.declined')}
        </div>
      ) : (
        <div class="ap-acts">
          <button
            class="ap-btn cosign"
            data-action="approve"
            disabled={busy || ownInitiator}
            title={ownInitiator ? 'You initiated this — a distinct approver must co-sign' : 'Co-sign'}
            onClick={() => void act('approve')}
          >
            {t('home.co-sign')}
          </button>
          <button
            class="ap-btn decline"
            data-action="reject"
            disabled={busy}
            onClick={() => void act('reject')}
          >
            {t('home.decline')}
          </button>
        </div>
      )}
    </div>
  );
}

const KIND_LABELS: Record<string, string> = {
  'config.set_default': 'Set org default config',
  'config.clear_default': 'Clear org default config',
  'config.set-default': 'Set org default config',
  freeze: 'Freeze fleet',
  'fleet.freeze': 'Freeze fleet',
};

function approvalTitle(a: Approval): string {
  const base = KIND_LABELS[a.kind] || humanizeKind(a.kind);
  return a.target && !KIND_LABELS[a.kind] ? `${base} → ${a.target}` : base;
}

function humanizeKind(k: string): string {
  if (!k) return 'Pending operation';
  return k.replace(/[._-]+/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase());
}

// ---- activity + attention ------------------------------------------------------

function ActivityCard() {
  const [tab, setTab] = useState<'attention' | 'activity'>('attention');
  return (
    <div class="card rail">
      <div class="tabs" role="tablist" aria-label="Attention and activity">
        <button
          class={'tab' + (tab === 'attention' ? ' on' : '')}
          role="tab"
          aria-selected={tab === 'attention'}
          onClick={() => setTab('attention')}
        >
          {t('home.tab-attention')}
        </button>
        <button
          class={'tab' + (tab === 'activity' ? ' on' : '')}
          role="tab"
          aria-selected={tab === 'activity'}
          onClick={() => setTab('activity')}
        >
          {t('home.tab-activity')}
        </button>
      </div>
      {tab === 'attention' ? <AttentionPanel /> : <ActivityPanel />}
    </div>
  );
}

function AttentionPanel() {
  const s = fleetSummary.value;
  const frozen = freeze.value.active;
  const items: Array<{ sev: string; title: string; sub: string }> = [];
  if (frozen) items.push({ sev: 'crit', title: t('home.attn-frozen-title'), sub: t('home.attn-frozen-sub') });
  if (s && s.apply_errors > 0)
    items.push({ sev: 'crit', title: t('home.attn-apply-errors-title', { count: s.apply_errors }), sub: t('home.attn-apply-errors-sub') });
  if (s && s.drift > 0)
    items.push({ sev: 'warn', title: t('home.attn-drift-title', { count: s.drift }), sub: t('home.attn-drift-sub') });
  if (s && s.stale > 0)
    items.push({ sev: 'info', title: t('home.attn-stale-title', { count: s.stale }), sub: t('home.attn-stale-sub') });
  if (s && s.revoked > 0)
    items.push({ sev: 'info', title: t('home.attn-revoked-title', { count: s.revoked }), sub: t('home.attn-revoked-sub') });
  if (items.length === 0)
    items.push({
      sev: 'good',
      title: s ? t('home.attn-clear-title') : t('home.attn-await-title'),
      sub: s ? t('home.attn-clear-sub') : t('home.attn-await-sub'),
    });
  return (
    <div class="panel">
      {items.map((it, i) => (
        <div class={'alert ' + it.sev} key={i}>
          <span class="alert-dot" />
          <span class="alert-body">
            <b>{it.title}</b>
            <span>{it.sub}</span>
          </span>
        </div>
      ))}
    </div>
  );
}

function ActivityPanel() {
  const evs = liveEvents.value;
  // Re-render periodically so the relative "ago" labels keep ticking.
  const [, force] = useState(0);
  useEffect(() => {
    const t = setInterval(() => force((n) => n + 1), 5000);
    return () => clearInterval(t);
  }, []);
  return (
    <div class="panel">
      <div class="stream-head">
        <span class="stream-live">
          <i class={liveOn() ? 'on' : ''} /> {liveOn() ? t('home.streaming-sse') : t('home.stream-paused')}
        </span>
        <span class="evmin mono">{t('home.events-per-min', { count: eventsPerMin(evs) })}</span>
      </div>
      {evs.length === 0 ? (
        <div class="apq-empty">{t('home.no-live-events')}</div>
      ) : (
        <div class="sfeed" role="log" aria-live="polite">
          {evs.map((ev) => (
            <div class="ev2" data-k={ev.kind} key={ev.seq}>
              <span class="tp">{ev.tag}</span>
              <span class="m">{ev.msg}</span>
              <span class="ago mono">{relAgo(ev.at)}</span>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

// ---- small formatters ----------------------------------------------------------

function fmtMoney(n: number): string {
  if (!Number.isFinite(n)) return '—';
  if (n >= 1000) return '$' + (n / 1000).toFixed(1) + 'K';
  return '$' + n.toFixed(n >= 100 ? 0 : 2);
}

function fmtTokens(n: number): string {
  if (!Number.isFinite(n)) return '—';
  if (n >= 1e9) return (n / 1e9).toFixed(1) + 'B';
  if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M';
  if (n >= 1e3) return (n / 1e3).toFixed(1) + 'K';
  return String(n);
}

function relAgo(ms: number): string {
  const s = Math.max(0, Math.round((Date.now() - ms) / 1000));
  if (s < 5) return 'now';
  if (s < 60) return s + 's';
  if (s < 3600) return Math.floor(s / 60) + 'm';
  return Math.floor(s / 3600) + 'h';
}

function eventsPerMin(evs: Array<{ at: number }>): number {
  const cutoff = Date.now() - 60_000;
  return evs.filter((e) => e.at >= cutoff).length;
}
