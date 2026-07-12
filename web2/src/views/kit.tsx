// /v2/kit — the ui-kit gallery (FRONTEND-V2-DESIGN.md §5-W1). Dev-only visual
// reference: every primitive rendered with mock data, so hub lanes see the intended
// look/feel and this lane feel-tests its own work. Not in the nav (router registers
// it out of HUB_ORDER); reachable by URL. Everything here is preview (mock).
import type { ComponentChildren } from 'preact';
import { useState, useEffect, useMemo } from 'preact/hooks';
import { PreviewPill } from '../wired.js';
import { t } from '../i18n.js';
import { loadRouteCss } from '../ui/cssloader.js';
import {
  Table, type Column,
  LineChart, Sparkline, StackedBars, Pareto,
  StatInstrument,
  CommandPalette, registerCommands, openPalette,
  ToastHost, pushToast, NotificationBell, NotificationCenter, pushNotification,
  Drawer, Tabs, Combobox, DatePicker, RangePicker, ProvenancePopover, EmptyState,
  type DateTimeValue, type DateRange,
} from '../ui/kit.js';

// ---- mock data (preview only) ----------------------------------------------

interface Dev { id: string; name: string; team: string; spend: number; mult: number; trend: number[]; }
const TEAMS = ['core', 'platform', 'growth', 'infra', 'data'];
const MOCK: Dev[] = Array.from({ length: 84 }, (_, i) => ({
  id: `dev-${i + 1}`,
  name: `agent-${String(i + 1).padStart(2, '0')}`,
  team: TEAMS[i % TEAMS.length],
  spend: Math.round(40 + Math.sin(i) * 30 + (i % 7) * 12),
  mult: +(1.1 + ((i * 37) % 90) / 100).toFixed(2),
  trend: Array.from({ length: 12 }, (_, k) => 20 + Math.round(Math.sin(i + k) * 8 + k)),
}));

const DAYS = Array.from({ length: 14 }, (_, i) => `D${i + 1}`);
const SERIES = [
  { label: 'reasoning', values: DAYS.map((_, i) => 60 + Math.round(Math.sin(i) * 18 + i * 2)), band: DAYS.map((_, i) => [50 + i, 78 + i] as [number, number]) },
  { label: 'codegen', values: DAYS.map((_, i) => 40 + Math.round(Math.cos(i) * 12 + i)) },
];
const STACK = TEAMS.map((team, gi) => ({ label: team, segments: [
  { label: 'reasoning', value: 30 + gi * 8 }, { label: 'codegen', value: 20 + gi * 4 }, { label: 'overhead', value: 10 + gi * 2 },
] }));
const PARETO = [
  { label: 'reasoning', value: 420 }, { label: 'file reads', value: 260 }, { label: 'codegen', value: 180 },
  { label: 'tool calls', value: 90 }, { label: 'grep/find', value: 55 }, { label: 'overhead', value: 30 },
];

// ---- gallery ---------------------------------------------------------------

function Section({ id, title, children }: { id: string; title: string; children: ComponentChildren }) {
  return (
    <section class="kit-demo-sec panel" aria-labelledby={`kd-${id}`}>
      <h2 id={`kd-${id}`} class="kit-demo-h2">{title}</h2>
      {children}
    </section>
  );
}

export default function KitDemo() {
  useMemo(() => void loadRouteCss('kit'), []);
  const [sel, setSel] = useState<Set<string>>(new Set());
  const [tab, setTab] = useState('overview');
  const [team, setTeam] = useState<string | null>('core');
  const [when, setWhen] = useState<DateTimeValue | null>(null);
  const [range, setRange] = useState<DateRange>({ start: null, end: null });
  const [drawer, setDrawer] = useState(false);

  useEffect(() => registerCommands([
    { id: 'kit.toast', label: t('kit.demo.cmdToast'), kind: t('kit.demo.cmdActions'), action: () => pushToast({ title: t('kit.demo.toastTitle'), tone: 'success' }) },
    { id: 'kit.drawer', label: t('kit.demo.cmdDrawer'), kind: t('kit.demo.cmdActions'), action: () => setDrawer(true) },
    ...TEAMS.map((tm) => ({ id: `kit.team.${tm}`, label: t('kit.demo.cmdTeam', { team: tm }), kind: t('kit.demo.cmdTeams'), action: () => setTeam(tm) })),
  ]), []);

  const columns: Column<Dev>[] = [
    { id: 'name', header: t('kit.demo.colAgent'), cell: (r) => <span class="mono">{r.name}</span>, sortValue: (r) => r.name },
    { id: 'team', header: t('kit.demo.colTeam'), cell: (r) => r.team, sortValue: (r) => r.team },
    { id: 'spend', header: t('kit.demo.colSpend'), align: 'end', cell: (r) => <span class="readout">${r.spend}</span>, sortValue: (r) => r.spend },
    { id: 'mult', header: t('kit.demo.colMult'), align: 'end', cell: (r) => <span class="readout">×{r.mult}</span>, sortValue: (r) => r.mult },
    { id: 'trend', header: t('kit.demo.colTrend'), cell: (r) => <Sparkline data={r.trend} ariaLabel={t('kit.demo.trendOf', { name: r.name })} /> },
  ];

  return (
    <main class="hub view-kit kit-demo">
      <ToastHost />
      <CommandPalette />
      <NotificationCenter />

      <header class="hub-head">
        <div>
          <h1>{t('kit.demo.title')}</h1>
          <p>{t('kit.demo.sub')}</p>
        </div>
        <div class="kit-demo-tools">
          <NotificationBell />
          <button type="button" class="kit-btn-ghost" onClick={openPalette}>⌘K {t('kit.demo.openPalette')}</button>
          <PreviewPill surface="kit" />
        </div>
      </header>

      <Section id="stat" title={t('kit.demo.secStats')}>
        <div class="kit-demo-stats">
          <StatInstrument label={t('pulse.mult')} value="×1.42" delta={{ label: '+0.06', dir: 'up', good: true }} spark={SERIES[0].values} sparkLabel={t('pulse.mult')}
            explain={<ProvenancePopover label={t('pulse.mult')} value="×1.42" provenance="assumed"
              formula="mult = 1 / R_effective" inputs={[{ label: 'R_effective', value: '0.704' }]}
              band={{ proven: '×1.21', realistic: '×1.42', optimistic: '×1.71' }} />} />
          <StatInstrument label={t('pulse.savings')} value="29.6%" delta={{ label: '+2.1pp', dir: 'up', good: true }} spark={SERIES[1].values} sparkColor="var(--sec-1)" sparkLabel={t('pulse.savings')} />
          <StatInstrument label={t('kit.demo.burn')} value="$1,284" delta={{ label: '+8%', dir: 'up', good: false }} caption={t('kit.demo.vsBudget')} />
          <StatInstrument label={t('pulse.horizon')} value="38" caption={t('pulse.horizonValue', { n: 38 })} delta={{ label: '0', dir: 'flat' }} />
        </div>
      </Section>

      <Section id="charts" title={t('kit.demo.secCharts')}>
        <div class="kit-demo-charts">
          <div><h3 class="kit-demo-h3">{t('kit.demo.lineTitle')}</h3><LineChart series={SERIES} xLabels={DAYS} ariaLabel={t('kit.demo.lineTitle')} fmtY={(v) => `$${Math.round(v)}`} /></div>
          <div><h3 class="kit-demo-h3">{t('kit.demo.stackTitle')}</h3><StackedBars groups={STACK} ariaLabel={t('kit.demo.stackTitle')} /></div>
          <div><h3 class="kit-demo-h3">{t('kit.demo.paretoTitle')}</h3><Pareto items={PARETO} ariaLabel={t('kit.demo.paretoTitle')} fmtY={(v) => `${Math.round(v)}`} /></div>
        </div>
      </Section>

      <Section id="table" title={t('kit.demo.secTable')}>
        <Table
          columns={columns} rows={MOCK} rowKey={(r) => r.id} caption={t('kit.demo.tableCap')}
          searchText={(r) => `${r.name} ${r.team}`} filterPlaceholder={t('kit.demo.tableFilter')}
          selectable selected={sel} onSelectionChange={setSel}
          bulkActions={<button type="button" class="kit-btn-ghost" onClick={() => pushToast({ title: t('kit.demo.bulkToast', { n: sel.size }), tone: 'info' })}>{t('kit.demo.bulkAction')}</button>}
          initialSort={{ col: 'spend', dir: 'desc' }}
          empty={<EmptyState title={t('kit.demo.emptyTitle')} body={t('kit.demo.emptyBody')} live />}
        />
      </Section>

      <Section id="controls" title={t('kit.demo.secControls')}>
        <div class="kit-demo-controls">
          <Tabs label={t('kit.demo.tabsLabel')} value={tab} onChange={setTab} items={[
            { id: 'overview', label: t('kit.demo.tabOverview'), panel: <p class="kit-demo-note">{t('kit.demo.tabOverviewBody')}</p> },
            { id: 'detail', label: t('kit.demo.tabDetail'), panel: <p class="kit-demo-note">{t('kit.demo.tabDetailBody')}</p> },
            { id: 'off', label: t('kit.demo.tabDisabled'), disabled: true },
          ]} />
          <div class="kit-demo-row">
            <Combobox label={t('kit.demo.teamPick')} value={team} onChange={setTeam} options={TEAMS.map((tm) => ({ value: tm, label: tm }))} placeholder={t('kit.demo.teamPick')} />
            <DatePicker label={t('kit.demo.datePick')} value={when} onChange={setWhen} withTime withTz />
            <RangePicker label={t('kit.demo.rangePick')} value={range} onChange={setRange} />
            <button type="button" class="kit-btn-ghost" onClick={() => setDrawer(true)}>{t('kit.demo.openDrawer')}</button>
            <button type="button" class="kit-btn-ghost" onClick={() => pushNotification({ kind: 'anomaly', title: t('kit.demo.notifTitle'), body: t('kit.demo.notifBody'), when: 'now' })}>{t('kit.demo.pushNotif')}</button>
          </div>
        </div>
      </Section>

      <Section id="empty" title={t('kit.demo.secEmpty')}>
        <EmptyState tone="positive" icon="✦" title={t('kit.demo.firstRunTitle')} body={t('kit.demo.firstRunBody')}
          action={<button type="button" class="kit-btn-ghost" onClick={() => pushToast({ title: t('kit.demo.started'), tone: 'success' })}>{t('kit.demo.firstRunCta')}</button>} />
      </Section>

      <Drawer open={drawer} onClose={() => setDrawer(false)} title={t('kit.demo.drawerTitle')}
        footer={<button type="button" class="kit-btn-ghost" onClick={() => setDrawer(false)}>{t('kit.close')}</button>}>
        <p class="kit-demo-note">{t('kit.demo.drawerBody')}</p>
      </Drawer>
    </main>
  );
}
