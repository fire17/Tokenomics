// Fleet — the who (FRONTEND-V2-DESIGN.md §2.5). The device roster is LIVE
// (GET /v1/fleet): a summary strip, a heatboard, and a full sortable/filterable/
// bulk-selectable table (the W1 kit Table), a device drawer, live-derived team
// segments, a LIVE compliance roll-up (GET /v1/fleet/compliance — including how many
// devices it CANNOT see) and a LIVE enrollment funnel (GET /v1/enroll/funnel, rendered
// exactly as served). The drawer's per-device usage trend is LIVE too (fleet/trend.tsx
// → GET /v1/devs/{id}/usage/daily). Per-device chat and batch/QR enroll remain preview
// seams (pilled) until their routes wire.
import { useEffect, useState } from 'preact/hooks';
import { Table, type Column } from '../ui/table.js';
import { Drawer } from '../ui/drawer.js';
import { Combobox } from '../ui/combobox.js';
import { Tabs } from '../ui/tabs.js';
import { StatInstrument } from '../ui/stat.js';
import { EmptyState } from '../ui/emptystate.js';
import { PreviewPill } from '../wired.js';
import { BulkActions } from '../fleet/bulk.js';
import { Heatboard } from '../fleet/heatboard.js';
import { CompliancePanel } from '../fleet/compliance.js';
import { TrendPanel } from '../fleet/trend.js';
import { liveEvents, liveConnected, subscribeLive } from '../live.js';
import {
  fetchFleet,
  teamSegments,
  statusTone,
  type FleetState,
  type DevState,
} from '../fleet/data.js';
import {
  fetchEnrollFunnel, KNOWN_FUNNEL_STAGES, ENROLL_FUNNEL_ROUTE, type EnrollFunnelDTO,
} from '../fleet/data.js';
import { PanelBody } from '../ui/panelstate.js';
import { type PanelState } from '../api.js';
import { t, fmtNumber, fmtDate } from '../i18n.js';

/** Live-activity strip — consumes the shared SSE channel (web2/src/live.ts), the
 *  same stream Pulse's activity feed reads. Real server events when connected;
 *  an honest empty otherwise (never a fabricated feed). */
function LiveStrip() {
  useEffect(() => subscribeLive(), []);
  const now = Date.now();
  const connected = liveConnected.value;
  const rows = liveEvents.value;
  return (
    <section class="panel" aria-label={t('pulse.activity')}>
      <div class="panel-head">
        <h2>{t('pulse.activity')}</h2>
        {connected ? <span class="live-dot">{t('fleet.liveTag')}</span> : <PreviewPill surface="pulse.activity" />}
      </div>
      {rows.length === 0 ? (
        <p class="muted" role="status">{t('pulse.activityEmpty')}</p>
      ) : (
        <ul class="activity-list">
          {rows.map((e) => (
            <li key={e.seq} class="activity">
              <span class={`activity-tag k-${e.kind}`}>{e.tag}</span>
              <span class="activity-msg">{e.msg}</span>
              <span class="activity-ago mono">{t('pulse.ago', { n: Math.max(0, Math.round((now - e.at) / 60000)) })}</span>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

function SummaryStrip({ st }: { st: Extract<FleetState, { kind: 'ok' }> }) {
  const s = st.summary;
  if (!s) return null;
  return (
    <section class="panel fleet-summary" aria-label={t('fleet.summary')}>
      <StatInstrument label={t('fleet.mult')} value={s.aggregate_multiplier != null ? `×${s.aggregate_multiplier.toFixed(2)}` : '—'} />
      <StatInstrument label={t('fleet.online')} value={`${fmtNumber(s.online)} / ${fmtNumber(st.devs.length)}`} caption={t('fleet.onlineCap')} />
      <StatInstrument label={t('fleet.onLatest')} value={fmtNumber(s.on_latest)} />
      <StatInstrument label={t('fleet.drift')} value={fmtNumber(s.drift)} />
      <StatInstrument label={t('fleet.pending')} value={fmtNumber(s.pending)} />
    </section>
  );
}

/** LIVE enrollment funnel — GET /v1/enroll/funnel, rendered EXACTLY as served.
 *
 *  There is no "minted" stage, and this panel does not manufacture one. Enrollment
 *  tokens are single-use and stored by hash, so the number ever minted is gone the
 *  moment it is redeemed; only the OUTSTANDING ones are knowable. Serving those as
 *  "minted" (the old client-side derivation did) made the funnel run backwards — the
 *  top bar shrank every time a device enrolled. So: outstanding tokens are shown as a
 *  separate fact under their own name, and the server's minted_note carries the honest
 *  account of the missing stage. */
function Funnel() {
  const [state, setState] = useState<PanelState<EnrollFunnelDTO>>({ kind: 'loading' });
  const [nonce, setNonce] = useState(0);
  useEffect(() => {
    const ac = new AbortController();
    setState({ kind: 'loading' });
    fetchEnrollFunnel(ac.signal).then(setState).catch(() => {});
    return () => ac.abort();
  }, [nonce]);

  return (
    <section class="panel" aria-label={t('fleet.funnel')}>
      <div class="panel-head">
        <h2>{t('fleet.funnel')}</h2>
        <PreviewPill surface="fleet.enroll" />
      </div>
      <PanelBody state={state} route={ENROLL_FUNNEL_ROUTE} onRetry={() => setNonce((n) => n + 1)}>
        {(data) => {
          const stages = data.stages ?? [];
          return (
            <>
              {stages.length === 0 ? (
                <p class="muted" role="status">{t('fleet.funnel.none')}</p>
              ) : (
                <ol class="funnel">
                  {stages.map((s) => (
                    <li key={s.stage} class="funnel-stage">
                      <span class="funnel-count readout">{fmtNumber(s.count)}</span>
                      {/* A stage this build has no copy for renders under the SERVER's name
                          rather than being dropped or renamed (forward-tolerance). */}
                      <span class="funnel-label">
                        {KNOWN_FUNNEL_STAGES.has(s.stage) ? t(`fleet.funnel.${s.stage}`) : s.stage}
                      </span>
                    </li>
                  ))}
                </ol>
              )}
              {data.tokens_outstanding != null ? (
                <p class="funnel-outstanding">
                  <span class="funnel-outstanding-n readout">{fmtNumber(data.tokens_outstanding)}</span>
                  <span class="muted">{t('fleet.funnel.outstanding')}</span>
                </p>
              ) : null}
              {/* The server's own explanation of the absent stage — verbatim. */}
              {data.minted_note ? <p class="muted">{data.minted_note}</p> : null}
              <p class="muted">{t('fleet.funnelNote')}</p>
            </>
          );
        }}
      </PanelBody>
    </section>
  );
}

function DeviceDrawer({ dev, onClose }: { dev: DevState; onClose: () => void }) {
  const rows: Array<[string, string]> = [
    ['fleet.f.id', dev.dev_id],
    ['fleet.f.status', dev.status || 'active'],
    ['fleet.f.team', dev.team_id || '—'],
    ['fleet.f.os', [dev.os, dev.arch].filter(Boolean).join(' / ') || '—'],
    ['fleet.f.agent', dev.agent_ver || '—'],
    ['fleet.f.cli', dev.cli_ver || '—'],
    ['fleet.f.enrolled', dev.enrolled_at ? fmtDate(dev.enrolled_at) : '—'],
    ['fleet.f.lastSeen', dev.last_seen ? fmtDate(dev.last_seen) : '—'],
    ['fleet.f.mult', dev.multiplier_effective != null ? `×${dev.multiplier_effective.toFixed(2)}` : '—'],
    ['fleet.f.consent', dev.consents?.scopes?.join(', ') || '—'],
  ];
  return (
    <Drawer open onClose={onClose} title={dev.name || dev.dev_id} idBase="dev">
      <dl class="dev-facts">
        {rows.map(([k, v]) => (
          <div key={k} class="dev-fact">
            <dt>{t(k)}</dt>
            <dd class="mono">{v}</dd>
          </div>
        ))}
      </dl>

      <div class="dev-section">
        <div class="panel-head"><h3>{t('fleet.trend')}</h3><PreviewPill surface="fleet.trend" /></div>
        {/* The MEASURED series (GET /v1/devs/{id}/usage/daily). It replaced a seeded
            LCG that invented a plausible 14-day curve from the device id — a device
            with no usage consent now says so, instead of drawing a flat zero line
            that reads as "this engineer did no work". */}
        <TrendPanel devId={dev.dev_id} />
      </div>

      <div class="dev-section">
        <div class="panel-head"><h3>{t('fleet.compliance')}</h3></div>
        {/* Scoped to THIS device — the route is fleet-wide, and an unscoped table in a
            per-device drawer would read as that device's findings while listing every
            device's. The preview pill rides inside the panel (it owns the key). */}
        <CompliancePanel devId={dev.dev_id} />
      </div>

      <div class="dev-section">
        <div class="panel-head"><h3>{t('fleet.chat')}</h3><PreviewPill surface="fleet.chat" /></div>
        <p class="muted">{t('fleet.chatPlaceholder')}</p>
      </div>
    </Drawer>
  );
}

export default function Fleet() {
  const [st, setSt] = useState<FleetState>({ kind: 'loading' });
  const [nonce, setNonce] = useState(0);
  const [tab, setTab] = useState('board');
  const [team, setTeam] = useState('');
  const [status, setStatus] = useState('');
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [dev, setDev] = useState<DevState | null>(null);

  useEffect(() => {
    const ac = new AbortController();
    fetchFleet(ac.signal).then(setSt).catch(() => {});
    return () => ac.abort();
  }, [nonce]);

  if (st.kind === 'loading') {
    return (
      <main class="hub view-fleet reveal">
        <Head />
        <p class="muted" role="status">{t('fleet.loading')}</p>
      </main>
    );
  }
  if (st.kind === 'error') {
    return (
      <main class="hub view-fleet reveal">
        <Head />
        <EmptyState live icon="⚠" title={t('fleet.unavailTitle')} body={t('fleet.unavailBody')}
          action={<button type="button" class="btn-quiet" onClick={() => setNonce((n) => n + 1)}>{t('fleet.retry')}</button>} />
      </main>
    );
  }
  if (st.kind === 'empty') {
    return (
      <main class="hub view-fleet reveal">
        <Head />
        <EmptyState live tone="positive" icon="◎" title={t('fleet.emptyTitle')} body={t('fleet.emptyBody')} />
      </main>
    );
  }

  const segments = teamSegments(st.devs);
  const teamOpts = [{ value: '', label: t('fleet.allTeams') }, ...segments.map((s) => ({ value: s.team, label: `${s.team} (${s.count})` }))];
  const statusOpts = [
    { value: '', label: t('fleet.allStatus') },
    { value: 'active', label: 'active' },
    { value: 'revoked', label: 'revoked' },
    { value: 'deprovisioned', label: 'deprovisioned' },
  ];
  const rows = st.devs.filter(
    (d) => (!team || (d.team_id || 'unassigned') === team) && (!status || (d.status || 'active') === status),
  );

  const columns: Column<DevState>[] = [
    {
      id: 'name', header: t('fleet.col.device'), width: '2fr',
      sortValue: (d) => (d.name || d.dev_id).toLowerCase(),
      cell: (d) => <button type="button" class="linklike" onClick={() => setDev(d)}>{d.name || d.dev_id}</button>,
    },
    {
      id: 'status', header: t('fleet.col.status'),
      sortValue: (d) => d.status || 'active',
      cell: (d) => <span class={`pill tone-${statusTone(d)}`}>{d.status || 'active'}</span>,
    },
    { id: 'team', header: t('fleet.col.team'), sortValue: (d) => d.team_id || '', cell: (d) => d.team_id || '—' },
    {
      id: 'mult', header: t('fleet.col.mult'), align: 'end',
      sortValue: (d) => d.multiplier_effective ?? 0,
      cell: (d) => <span class="readout">{d.multiplier_effective != null ? `×${d.multiplier_effective.toFixed(2)}` : '—'}</span>,
    },
    {
      id: 'seen', header: t('fleet.col.lastSeen'), align: 'end',
      sortValue: (d) => (d.last_seen ? Date.parse(d.last_seen) : 0),
      cell: (d) => (d.last_seen ? fmtDate(d.last_seen) : '—'),
    },
  ];

  return (
    <main class="hub view-fleet reveal">
      <Head live />
      <SummaryStrip st={st} />

      <section class="panel">
        <div class="panel-head">
          <Tabs
            items={[{ id: 'board', label: t('fleet.tab.board') }, { id: 'table', label: t('fleet.tab.table') }]}
            value={tab}
            onChange={setTab}
            label={t('fleet.viewMode')}
          />
          <div class="fleet-filters">
            <Combobox options={teamOpts} value={team} onChange={setTeam} label={t('fleet.teamFilter')} idBase="team" />
            <Combobox options={statusOpts} value={status} onChange={setStatus} label={t('fleet.statusFilter')} idBase="status" />
          </div>
        </div>

        {tab === 'board' ? (
          <Heatboard devs={rows} onSelect={setDev} />
        ) : (
          <Table<DevState>
            columns={columns}
            rows={rows}
            rowKey={(d) => d.dev_id}
            caption={t('fleet.tableCaption')}
            searchText={(d) => `${d.name || ''} ${d.dev_id} ${d.team_id || ''} ${d.os || ''} ${d.status || ''}`}
            filterPlaceholder={t('fleet.search')}
            selectable
            selected={selected}
            onSelectionChange={setSelected}
            initialSort={{ col: 'seen', dir: 'desc' }}
            bulkActions={
              <BulkActions
                selected={selected}
                rosterSize={st.devs.length}
                onApplied={() => { setSelected(new Set()); setNonce((n) => n + 1); }}
              />
            }
            empty={<EmptyState live title={t('fleet.noMatch')} body={t('fleet.noMatchBody')} />}
          />
        )}
      </section>

      <LiveStrip />

      <div class="fleet-grid">
        <section class="panel" aria-label={t('fleet.teams')}>
          <div class="panel-head"><h2>{t('fleet.teams')}</h2><PreviewPill surface="fleet.teams" /></div>
          <ul class="team-list">
            {segments.map((s) => (
              <li key={s.team} class="team-row">
                <span class="team-name">{s.team}</span>
                <span class="team-count readout">{fmtNumber(s.count)}</span>
              </li>
            ))}
          </ul>
          <p class="muted">{t('fleet.teamsNote')}</p>
        </section>
        <Funnel />

        {/* Fleet-wide compliance. It lived ONLY in the device drawer, which meant the
            one figure that says how much of the fleet this audit cannot see
            (devs_unreported — every device that never filed a reconcile brief) had
            nowhere to render. A per-device view cannot disclose a fleet-wide blind
            spot; this panel does. */}
        <section class="panel fleet-compliance-panel" aria-label={t('fleet.compliance')}>
          <div class="panel-head"><h2>{t('fleet.compliance')}</h2></div>
          <CompliancePanel />
        </section>
      </div>

      {dev ? <DeviceDrawer dev={dev} onClose={() => setDev(null)} /> : null}
    </main>
  );
}

// LIVE tag only when the roster actually loaded (st.kind==='ok'); claiming LIVE
// over a failed/empty/loading fetch is a false live-claim (honesty creed).
function Head({ live }: { live?: boolean }) {
  return (
    <header class="hub-head">
      <div>
        <h1>{t('fleet.title')}</h1>
        <p>{t('fleet.sub')}</p>
      </div>
      {live ? <span class="live-dot">{t('fleet.liveTag')}</span> : null}
    </header>
  );
}
