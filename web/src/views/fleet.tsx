// Fleet heatboard (W-SPA-FLEET): the always-on fleet visibility surface.
//
//  - Hero: the fleet summary's ABSOLUTE aggregate multiplier
//    (summary.aggregate_multiplier, RES-3b) rendered VERBATIM — never
//    recomputed client-side, never the edit→preview FleetDelta RATIO
//    (VAL-FLEET-005/008); "—" when null (VAL-FLEET-006); prior-period delta
//    sub-claim ONLY when the server ships a baseline (VAL-FLEET-007).
//  - KPI strip: summary counts rendered verbatim (VAL-FLEET-009).
//  - Heatboard grid (role=grid): one tile per dev, viridis fill + numeric ×
//    in-tile (VAL-FLEET-004), red apply-error corner badge, greyed+lock
//    revoked state (VAL-FLEET-011), explicit consent off-state
//    (VAL-FLEET-013). One SSE patch → one Signal → ONE tile re-render
//    (VAL-FLEET-010) — tiles subscribe to their own signal only.
//  - Paged feed: first page ≤100 (VAL-FLEET-003), "load more" advances the
//    `next` cursor (VAL-FLEET-001); warm loads 304 without a re-render
//    (VAL-FLEET-002).
//  - 0-devs onboarding empty-state: display-once enrollment token CTA
//    (VAL-FLEET-015/016).
import { useEffect, useRef, useState } from 'preact/hooks';
import type { DevState, EnrollTokenMint } from '../api.gen.js';
import { useFocusTrap } from '../a11y.js';
import {
  devIds,
  devSignal,
  devCount,
  offline,
  fleetEtag,
  fleetSummary,
  nextCursor,
  applyFleetSnapshot,
  appendFleetPage,
  lastSyncedAt,
  teamFilter,
} from '../store.jsx';
import { getFleet, mintEnrollToken } from '../api.js';
import { LoadError } from '../components/loaderror.jsx';
import { t, fmtDate } from '../i18n.js';
import { acquire, release } from '../sse.js';
import { RouteLink } from '../router.jsx';
import { can } from '../session.jsx';
import {
  consentGranted,
  formatKPI,
  formatMultiplier,
  heroDelta,
  tileColors,
  tileState,
} from '../fleetmodel.js';
import { addCatalog } from '../i18n.js';
import { fleetCatalog } from '../i18n/fleet.js';

// This view's strings ride THIS chunk, not the first-paint catalog (board #15).
// Merged at module eval — before any component below renders.
addCatalog(fleetCatalog);

// Per-tile render counters — browser evidence for the one-event→one-tile
// invariant (VAL-FLEET-010): after an SSE patch exactly one data-rc changes.
const renderCounts = new Map<string, number>();

export function FleetView() {
  const [loaded, setLoaded] = useState(false);
  const [loadErr, setLoadErr] = useState(false);
  const [drawerDev, setDrawerDev] = useState<string | null>(null);

  function refresh() {
    void loadFleet().then((ok) => {
      setLoadErr(!ok);
      setLoaded(true);
    });
  }

  useEffect(() => {
    // This view is a live-data consumer: it owns a reference on the app's
    // single SSE stream; releasing on unmount closes it when it is the last
    // consumer (SPA-021/022).
    acquire();
    refresh();
    return () => release();
  }, []);

  const ids = devIds.value;
  // A fetch failure with NO cached devices is an ERROR, not a genuinely-empty
  // fleet (A4 R0-2): show the retry surface, never the "enroll your first
  // device" onboarding empty-state. Cached devices keep rendering read-only
  // (the shell's staleness banner explains offline).
  const errored = loaded && loadErr && ids.length === 0;
  const empty = loaded && !loadErr && ids.length === 0;

  // Team filter (VAL-SPA-TEAMS-UI-001): narrows the device list to one team_id.
  // The hero/KPI strip keep the SERVER fleet summary verbatim — the filter
  // scopes the board, it never recomputes the aggregate client-side.
  const teams = Array.from(new Set(ids.map((id) => devSignal(id).value.team_id).filter(Boolean) as string[])).sort();
  const team = teamFilter.value;
  const visible = team ? ids.filter((id) => devSignal(id).value.team_id === team) : ids;

  return (
    <div class="view-fleet" data-offline={offline.value ? '1' : '0'}>
      <HeroAggregate />
      <KpiStrip />
      {(teams.length > 0 || team !== '') && (
        <label class="muted" data-team-filter-box="1">
          {t('fleet.teamFilter.label')}{' '}
          <select
            data-team-filter
            value={team}
            onChange={(e) => {
              teamFilter.value = (e.currentTarget as HTMLSelectElement).value;
            }}
          >
            <option value="">{t('fleet.teamFilter.all')}</option>
            {teams.map((tm) => (
              <option key={tm} value={tm}>
                {tm}
              </option>
            ))}
          </select>
        </label>
      )}
      {!loaded && ids.length === 0 ? (
        <HeatboardSkeleton />
      ) : errored ? (
        <LoadError onRetry={refresh} />
      ) : empty ? (
        <EmptyFleet />
      ) : team && visible.length === 0 ? (
        <p class="muted" data-team-empty="1">{t('fleet.teamFilter.empty', { team })}</p>
      ) : (
        <Heatboard ids={visible} onOpen={(id) => setDrawerDev(id)} />
      )}
      {nextCursor.value && (
        <button class="btn btn-quiet load-more" data-action="load-more" onClick={() => void loadMore()}>
          {t('fleet.loadMore')}
        </button>
      )}
      {drawerDev && <DevDrawer devId={drawerDev} onClose={() => setDrawerDev(null)} />}
    </div>
  );
}

async function loadFleet(): Promise<boolean> {
  try {
    const res = await getFleet(fleetEtag.value);
    if (res.notModified) {
      // Content unchanged — still a successful sync; NOTHING re-renders
      // (VAL-FLEET-002: the 304 path never touches the dev signals).
      lastSyncedAt.value = Date.now();
      return true;
    }
    if (res.page) {
      fleetEtag.value = res.etag;
      applyFleetSnapshot(res.page);
    }
    return true;
  } catch {
    // Unreachable server: the cached fleet stays rendered read-only and the
    // shell shows the amber staleness banner (SPA-018). Nothing throws to UI;
    // the caller distinguishes error-vs-empty for the no-cache first load.
    return false;
  }
}

async function loadMore(): Promise<void> {
  const cursor = nextCursor.value;
  if (!cursor) return;
  try {
    const res = await getFleet(undefined, cursor);
    if (res.page) appendFleetPage(res.page);
  } catch {
    // Offline: the load-more button stays; the banner explains.
  }
}

// ---- hero (VAL-FLEET-005..008) ------------------------------------------------

function HeroAggregate() {
  const summary = fleetSummary.value;
  // THE figure: summary.aggregate_multiplier VERBATIM. null/absent → "—",
  // never ×1, never a client-side mean, never preview.fleet_delta.Aggregate.
  const value = summary ? summary.aggregate_multiplier : null;
  const delta = heroDelta(summary);
  return (
    <section class="fleet-hero" aria-label="Fleet aggregate multiplier">
      <div class="hero-value" data-hero-aggregate={value === null ? 'null' : String(value)}>
        {formatMultiplier(value)}
      </div>
      <div class="hero-sub muted" data-hero-devs={summary?.aggregate_devs ?? 0}>
        {summary && summary.aggregate_devs > 0
          ? t('fleet.hero.devsWeighted', { count: summary.aggregate_devs })
          : t('fleet.hero.noData')}
      </div>
      {delta !== null && (
        <div class="hero-delta" data-hero-delta={delta}>
          {delta}
        </div>
      )}
    </section>
  );
}

// ---- KPI strip (VAL-FLEET-009) --------------------------------------------------

function KpiStrip() {
  const s = fleetSummary.value;
  const kpis: Array<{ key: string; label: string; value: string; red?: boolean }> = [
    { key: 'online', label: t('fleet.kpi.online'), value: formatKPI(s?.online) },
    { key: 'revoked', label: t('fleet.kpi.revoked'), value: formatKPI(s?.revoked) },
    { key: 'stale', label: t('fleet.kpi.stale'), value: formatKPI(s?.stale) },
    { key: 'on-latest', label: t('fleet.kpi.onLatest'), value: formatKPI(s?.on_latest) },
    { key: 'drift', label: t('fleet.kpi.drift'), value: formatKPI(s?.drift) },
    {
      key: 'apply-errors',
      label: t('fleet.kpi.applyErrors'),
      value: formatKPI(s?.apply_errors),
      red: (s?.apply_errors ?? 0) > 0,
    },
    {
      key: 'pending-rollout',
      label: t('fleet.kpi.pendingRollout'),
      value: s ? `${s.pending_rollout_pct}%` : '—',
    },
    { key: 'freeze', label: t('fleet.kpi.freeze'), value: s ? (s.freeze ? t('fleet.kpi.frozen') : t('fleet.kpi.freezeOff')) : '—' },
  ];
  return (
    <ul class="kpi-strip" aria-label="Fleet KPIs">
      {kpis.map((k) => (
        <li key={k.key} class={'kpi' + (k.red ? ' kpi-red' : '')} data-kpi={k.key} data-kpi-value={k.value}>
          <span class="kpi-value">{k.value}</span>
          <span class="kpi-label">{k.label}</span>
        </li>
      ))}
    </ul>
  );
}

// ---- heatboard grid (VAL-FLEET-004/010/011/013/019) ------------------------------

// VIRT_THRESHOLD is the tile count above which the heatboard virtualizes via
// content-visibility:auto (VAL-FLEET-019). ~200 keeps small/medium fleets fully
// eager while large fleets (≤~1000 in v1) skip offscreen work.
const VIRT_THRESHOLD = 200;

function Heatboard({ ids, onOpen }: { ids: string[]; onOpen: (id: string) => void }) {
  const gridRef = useRef<HTMLDivElement>(null);
  const [focusIdx, setFocusIdx] = useState(0);

  // Roving tabindex + arrow-key navigation (WCAG grid pattern; a11y §7).
  function onKeyDown(e: KeyboardEvent) {
    const cols = columnCount(gridRef.current);
    let next = focusIdx;
    switch (e.key) {
      case 'ArrowRight':
        next = Math.min(ids.length - 1, focusIdx + 1);
        break;
      case 'ArrowLeft':
        next = Math.max(0, focusIdx - 1);
        break;
      case 'ArrowDown':
        next = Math.min(ids.length - 1, focusIdx + cols);
        break;
      case 'ArrowUp':
        next = Math.max(0, focusIdx - cols);
        break;
      case 'Home':
        next = 0;
        break;
      case 'End':
        next = ids.length - 1;
        break;
      case 'Enter':
      case ' ':
        e.preventDefault();
        onOpen(ids[focusIdx]);
        return;
      default:
        return;
    }
    e.preventDefault();
    setFocusIdx(next);
    const cell = gridRef.current?.querySelector<HTMLElement>(`[data-dev-id="${CSS.escape(ids[next])}"]`);
    cell?.focus();
  }

  // Virtualize above ~200 tiles (VAL-FLEET-019): each tile gets
  // content-visibility:auto (via .heatboard-virt) so offscreen tiles skip
  // rendering/layout/paint — supporting ≤~1000 tiles without realizing every one
  // at once, while scrolling reveals them correctly. Below the threshold every
  // tile renders eagerly (small fleets pay nothing).
  const virt = ids.length > VIRT_THRESHOLD;

  return (
    <div
      class="heatboard"
      role="grid"
      aria-label={`Fleet heatboard, ${ids.length} devices`}
      onKeyDown={onKeyDown}
    >
      <div
        class={'heatboard-row' + (virt ? ' heatboard-virt' : '')}
        role="row"
        ref={gridRef}
        data-virt={virt ? '1' : '0'}
      >
        {ids.map((id, i) => (
          <DevTile
            key={id}
            devId={id}
            virt={virt}
            tabIdx={i === focusIdx ? 0 : -1}
            onOpen={() => {
              setFocusIdx(i);
              onOpen(id);
            }}
          />
        ))}
      </div>
    </div>
  );
}

// HeatboardSkeleton preserves the grid layout during the first load
// (VAL-UI-011) — placeholder tiles, not a bare spinner, so nothing shifts when
// the real tiles arrive.
function HeatboardSkeleton() {
  return (
    <div class="heatboard heatboard-skeleton" aria-hidden="true" data-skeleton="heatboard">
      <div class="heatboard-row">
        {Array.from({ length: 12 }, (_, i) => (
          <div key={i} class="tile skeleton" />
        ))}
      </div>
    </div>
  );
}

function columnCount(row: HTMLElement | null): number {
  if (!row) return 1;
  const style = getComputedStyle(row);
  const cols = style.gridTemplateColumns.split(' ').filter(Boolean).length;
  return Math.max(1, cols);
}

function DevTile({ devId, virt, tabIdx, onOpen }: { devId: string; virt: boolean; tabIdx: number; onOpen: () => void }) {
  // THE surgical-update contract: this component reads ONLY its own dev's
  // signal, so an SSE patch to dev X re-renders exactly X's tile
  // (VAL-FLEET-010).
  const dev = devSignal(devId).value;
  const rc = (renderCounts.get(devId) ?? 0) + 1;
  renderCounts.set(devId, rc);

  const state = tileState(dev);
  const mult = dev.multiplier_effective;
  const label = dev.name || devId;
  const errs = dev.apply_errors?.length ?? 0;

  // Viridis fill only for a live, consented metric; degraded states use the
  // neutral stylesheet classes (never a fabricated color for missing data).
  const colors = state === 'ok' && typeof mult === 'number' ? tileColors(mult) : null;

  // Virtualization (VAL-FLEET-019): above the threshold the tile's inner content
  // is realized ONLY while it is near the viewport (IntersectionObserver), so an
  // offscreen tile stays a lightweight, un-realized slot — the realized DOM stays
  // far below the tile count for a ≤~1000-dev fleet. The OUTER cell is always in
  // the DOM (with data-dev-id/tabindex/aria + its own signal subscription), so
  // arrow-key navigation, the one-event→one-tile invariant, and the viridis fill
  // are unchanged. Below the threshold every tile is realized eagerly (small
  // fleets pay nothing and keep byte-identical behavior). content-visibility:auto
  // (CSS) additionally lets a real browser skip painting the realized-but-offscreen
  // slots. `shown` toggles both ways so the realized set stays bounded on scroll.
  const tileRef = useRef<HTMLDivElement>(null);
  const [shown, setShown] = useState(!virt);
  useEffect(() => {
    if (!virt) {
      setShown(true);
      return;
    }
    const el = tileRef.current;
    if (!el || typeof IntersectionObserver === 'undefined') {
      setShown(true); // no IO support ⇒ degrade to eager (never hide data)
      return;
    }
    const io = new IntersectionObserver(
      (entries) => {
        for (const e of entries) setShown(e.isIntersecting);
      },
      { rootMargin: '400px' },
    );
    io.observe(el);
    return () => io.disconnect();
  }, [virt]);

  return (
    <div
      ref={tileRef}
      role="gridcell"
      tabIndex={tabIdx}
      class={'tile tile-' + state}
      style={colors ? { backgroundColor: colors.bg, color: colors.fg } : undefined}
      data-dev-id={devId}
      data-state={state}
      data-status={dev.status || 'unknown'}
      data-mult={typeof mult === 'number' ? String(mult) : ''}
      data-rc={rc}
      data-realized={shown ? '1' : '0'}
      aria-label={tileAriaLabel(label, dev, state)}
      onClick={onOpen}
    >
      {!shown ? null : (
      <>
      {errs > 0 && (
        <span class="tile-badge-error" data-badge-errors={errs} title={`${errs} apply error(s)`}>
          {errs}
        </span>
      )}
      {/* Drift badge (VAL-ROLLOUT-005): a dev whose applied_rev ≠ desired_rev
          shows a visible badge with a shape/label — NOT color alone
          (VAL-UI-004) — mirroring the version-histogram pending overlay. */}
      {dev.drift && (
        <span class="tile-badge-drift" data-badge-drift="1" title="drifted — applied ≠ desired">
          {t('fleet.tile.driftBadge')}
        </span>
      )}
      {/* The numeric × is shown ONLY for a live, consented metric (state 'ok').
          Any degraded state renders "—" (or the lock) — never a lingering,
          stale multiplier that a merge-patch omitted rather than cleared, so a
          consent-off / no-data tile can never display a fabricated figure
          (VAL-FLEET-013, honest-empty P13/P18). */}
      <div class="tile-mult">{state === 'revoked' ? '🔒' : state === 'ok' ? formatMultiplier(mult) : '—'}</div>
      <div class="tile-name" title={devId}>
        {label}
      </div>
      {state === 'consent-off' && (
        <div class="tile-off-copy" data-off-copy="1">
          {t('fleet.tile.consentOff')}
        </div>
      )}
      {state === 'pending-consent' && <div class="tile-off-copy">{t('fleet.tile.pendingConsent')}</div>}
      </>
      )}
    </div>
  );
}

function tileAriaLabel(label: string, dev: DevState, state: string): string {
  const parts = [label];
  if (state === 'revoked') parts.push('revoked, locked');
  else if (state === 'consent-off') parts.push('telemetry off, consent revoked, no fresh data');
  else if (state === 'pending-consent') parts.push('awaiting consent');
  else parts.push('multiplier ' + formatMultiplier(dev.multiplier_effective));
  if ((dev.apply_errors?.length ?? 0) > 0) parts.push(`${dev.apply_errors!.length} apply errors`);
  if (dev.drift) parts.push('drifted from desired config');
  return parts.join(', ');
}

// ---- DevDrawer (VAL-FLEET-012) ----------------------------------------------------

function DevDrawer({ devId, onClose }: { devId: string; onClose: () => void }) {
  const dev = devSignal(devId).value;

  // Modal focus management (VAL-UI-006): Tab/Shift+Tab cycle within the drawer,
  // Esc closes it, and focus returns to the invoking tile on close.
  const drawerRef = useRef<HTMLElement>(null);
  useFocusTrap(drawerRef, onClose);

  const granted = consentGranted(dev);
  const drift = !!dev.drift;

  return (
    <aside
      ref={drawerRef}
      class="dev-drawer"
      role="dialog"
      aria-modal="true"
      tabIndex={-1}
      data-drawer={devId}
      aria-label={`Device ${dev.name || devId}`}
    >
      <header class="drawer-head">
        <h3>{dev.name || devId}</h3>
        <button class="btn btn-quiet" data-action="drawer-close" onClick={onClose} aria-label={t('fleet.drawer.close')}>
          ✕
        </button>
      </header>
      <dl class="drawer-fields">
        <dt>{t('fleet.drawer.status')}</dt>
        <dd data-drawer-field="status">{dev.status || '—'}</dd>
        <dt>{t('fleet.drawer.version')}</dt>
        <dd data-drawer-field="version">{dev.agent_ver || '—'}</dd>
        <dt>{t('fleet.drawer.build')}</dt>
        <dd data-drawer-field="build_id">{dev.build_id || '—'}</dd>
        <dt>{t('fleet.drawer.cli')}</dt>
        <dd data-drawer-field="cli_ver">{dev.cli_ver || '—'}</dd>
        <dt>{t('fleet.drawer.multiplier')}</dt>
        <dd data-drawer-field="multiplier">{granted ? formatMultiplier(dev.multiplier_effective) : '—'}</dd>
        <dt>{t('fleet.drawer.activeRecs')}</dt>
        <dd data-drawer-field="active_recs">
          {dev.active_recs && dev.active_recs.length > 0 ? dev.active_recs.join(', ') : '—'}
        </dd>
        <dt>{t('fleet.drawer.appliedRev')}</dt>
        <dd data-drawer-field="applied_rev">{dev.applied_rev || '—'}</dd>
        <dt>{t('fleet.drawer.desiredRev')}</dt>
        <dd data-drawer-field="desired_rev">{dev.desired_rev || '—'}</dd>
        <dt>{t('fleet.drawer.drift')}</dt>
        <dd data-drawer-field="drift" class={drift ? 'warn' : ''}>
          {drift ? t('fleet.drawer.driftValue') : t('fleet.drawer.converged')}
        </dd>
        <dt>{t('fleet.drawer.lastSynced')}</dt>
        <dd data-drawer-field="last_seen">{dev.last_seen ? fmtDate(dev.last_seen) : '—'}</dd>
        <dt>{t('fleet.drawer.lastReport')}</dt>
        <dd data-drawer-field="last_report_at">{dev.last_report_at ? fmtDate(dev.last_report_at) : '—'}</dd>
        <dt>{t('fleet.drawer.consent')}</dt>
        <dd data-drawer-field="consent">
          {dev.consents?.status || 'revoked'}
          {granted && dev.consents!.scopes.length > 0 && (
            <span class="muted"> ({dev.consents!.scopes.join(', ')})</span>
          )}
        </dd>
      </dl>
      {dev.apply_errors && dev.apply_errors.length > 0 && (
        <div class="drawer-errors" data-drawer-field="apply_errors">
          <h4>{t('fleet.drawer.applyErrors')}</h4>
          <ul>
            {dev.apply_errors.map((e) => (
              <li key={e.rec_id}>
                <code>{e.rec_id}</code>: {e.msg}
              </li>
            ))}
          </ul>
        </div>
      )}
      <div class="drawer-links">
        <RouteLink href={'/devs/' + encodeURIComponent(devId)}>{t('fleet.drawer.detailsLink')}</RouteLink>
        {' · '}
        <RouteLink href={'/devs/' + encodeURIComponent(devId) + '/skills'}>{t('fleet.drawer.skillsLink')}</RouteLink>
      </div>
    </aside>
  );
}

// ---- 0-devs onboarding empty state (VAL-FLEET-015/016) -----------------------------

function EmptyFleet() {
  // The minted token lives ONLY in this component's ephemeral state: no
  // store, no localStorage, gone on navigation (display-once, P9).
  const [mint, setMint] = useState<EnrollTokenMint | null>(null);
  const [err, setErr] = useState('');

  return (
    <div class="fleet-empty" data-empty-state="1">
      <h2>{t('fleet.empty.title')}</h2>
      <p class="muted">
        {t('fleet.empty.body')}
      </p>
      {!mint && can('manage_admins') && (
        <button
          class="btn btn-primary"
          data-action="mint-enroll-token"
          onClick={async () => {
            try {
              setMint(await mintEnrollToken('first-device'));
            } catch {
              setErr(t('fleet.empty.mint_failed'));
            }
          }}
        >
          {t('fleet.empty.createToken')}
        </button>
      )}
      {!mint && !can('manage_admins') && (
        <p class="muted">{t('fleet.empty.askAdmin')}</p>
      )}
      {err && <p class="warn">{err}</p>}
      {mint && (
        <div class="enroll-once" data-enroll-once="1">
          <p class="warn">{t('fleet.empty.shownOnce')}</p>
          <dl>
            <dt>{t('fleet.empty.token')}</dt>
            <dd>
              <code data-enroll-token>{mint.token}</code>
            </dd>
            <dt>{t('fleet.empty.installCmd')}</dt>
            <dd>
              <code data-enroll-cmd>{mint.install_cmd}</code>
            </dd>
            <dt>{t('fleet.empty.expires')}</dt>
            <dd>{fmtDate(mint.expires_at)}</dd>
          </dl>
        </div>
      )}
    </div>
  );
}
