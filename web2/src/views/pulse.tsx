// Pulse — the command deck (FRONTEND-V2-DESIGN.md §2.1). One glance = fleet state:
// the expanded Platonic bar (with claim toggle + opt↔proven reach), the vitals
// instrument cluster, a LIVE fleet-spend sparkline (verbatim server data +
// coverage stamp), the anomaly rail, the Next-Best-Action card, and the fleet
// activity feed. Live figures render verbatim; every mock surface wears a pill.
import { useEffect, useState } from 'preact/hooks';
import { useRoll } from '../ui/tween.js';
import { evaluation, claim } from '../store.js';
import { ExpandedBar } from '../bar/spine.js';
import { PreviewPill } from '../wired.js';
import { navigate } from '../router.js';
import { Sparkline } from '../pulse/sparkline.js';
import {
  fetchSpend, burn, nextBestAction, fetchAnomalies,
  anomalyVerdict, baselineComputed, ANOMALIES_ROUTE,
  type SpendState, type AnomaliesDTO, type AnomalyVerdict,
} from '../pulse/data.js';
import { PanelBody } from '../ui/panelstate.js';
import { type PanelState } from '../api.js';
import { liveEvents, liveConnected, subscribeLive } from '../live.js';
import { t, fmtNumber, fmtPercent, fmtCurrency, fmtDate } from '../i18n.js';


function Vital({ label, value, cap }: { label: string; value: string; cap?: string }) {
  return (
    <div class="vital">
      <span class="vital-label">{label}</span>
      <span class="vital-value readout">{value}</span>
      {cap ? <span class="vital-cap">{cap}</span> : null}
    </div>
  );
}

/** LIVE fleet-spend sparkline (no preview pill — verbatim server data). Distinct
 *  loading / error / empty / ok states, never a fabricated line. */
function SpendPanel() {
  const [state, setState] = useState<SpendState>({ kind: 'loading' });
  const [nonce, setNonce] = useState(0);
  useEffect(() => {
    const ac = new AbortController();
    fetchSpend(ac.signal)
      .then(setState)
      .catch(() => {}); // aborted on unmount
    return () => ac.abort();
  }, [nonce]);

  return (
    <section class="panel spend-panel" aria-label={t('pulse.spend.title')}>
      <div class="panel-head">
        <h2>{t('pulse.spend.title')}</h2>
        <span class="live-dot" title={t('pulse.spend.live')}>{t('pulse.spend.live')}</span>
      </div>
      {state.kind === 'loading' && <p class="muted" role="status">{t('pulse.spend.loading')}</p>}
      {state.kind === 'ok' && (
        <div>
          <Sparkline values={state.points} label={t('pulse.spend.title')} />
          {/* One bucket is not a trend. Say so, instead of drawing an invisible line
              under a caption that claims a series (honesty creed). */}
          {state.points.length < 2 && (
            <p class="muted" role="status">{t('kit.chart.sparse', { n: state.points.length })}</p>
          )}
          <p class="muted readout">
            {t('pulse.spend.tokens', { n: fmtNumber(state.points.reduce((a, b) => a + b, 0)) })}
            {' · '}
            {t('pulse.spend.coverage', { status: state.coverage.status })}
            {state.coverage.since ? t('pulse.spend.since', { date: fmtDate(state.coverage.since) }) : ''}
          </p>
        </div>
      )}
      {state.kind === 'empty' && (
        <div class="empty-inline" role="status">
          <strong>{t('pulse.spend.empty')}</strong>
          <span class="muted">{t('pulse.spend.emptyBody')}</span>
        </div>
      )}
      {state.kind === 'error' && (
        <div class="empty-inline" role="status">
          <strong>{t('pulse.spend.unavail')}</strong>
          <span class="muted">{t('pulse.spend.unavailBody')}</span>
          <button class="btn-quiet" onClick={() => setNonce((n) => n + 1)}>{t('pulse.spend.retry')}</button>
        </div>
      )}
    </section>
  );
}

/** The baseline window is a range of CALENDAR DAYS (the server sends 2026-07-09), so it
 *  renders without a clock time it never measured. */
const DAY_FMT: Intl.DateTimeFormatOptions = { year: 'numeric', month: 'short', day: 'numeric' };

/** The dispersion statistic, named. An unrecognized kind renders the server's own
 *  word rather than a guess — forward-tolerance, not invention. */
function kindLabel(kind: string): string {
  if (kind === 'mad') return t('pulse.anom.kind.mad');
  if (kind === 'mean_abs_dev') return t('pulse.anom.kind.meanad');
  if (kind === 'none') return t('pulse.anom.kind.none');
  return kind;
}

/** The STATED baseline. Every z above is (usd − median) / σ-equivalent; if the reader
 *  cannot see the median, the sample and the flag line, the z is an accusation they
 *  cannot argue with. Figures the server never computed (a sample below the minimum)
 *  render as "not computed", never as $0.00. */
function BaselineBlock({ data }: { data: AnomaliesDTO }) {
  const b = data.baseline;
  if (!b) return null;
  const computed = baselineComputed(b);
  const hasSpread = computed && b.dispersion_kind !== 'none' && b.sigma_usd > 0;
  const facts: Array<[string, string]> = [
    [t('pulse.anom.statistic'), b.statistic],
    [t('pulse.anom.median'), computed ? fmtCurrency(b.median_usd) : t('pulse.anom.notComputed')],
    [
      t('pulse.anom.dispersion'),
      // Three distinct worlds, three distinct sentences. With no computed baseline there
      // is no dispersion to speak of — saying "every measured day is identical" over a
      // sample of ZERO days would describe days that do not exist.
      !computed
        ? t('pulse.anom.notComputed')
        : hasSpread
          ? t('pulse.anom.dispersionValue', {
              usd: fmtCurrency(b.dispersion_usd),
              kind: kindLabel(b.dispersion_kind),
              sigma: fmtCurrency(b.sigma_usd),
            })
          : t('pulse.anom.dispersionNone'),
    ],
    [
      t('pulse.anom.sample'),
      t('pulse.anom.sampleValue', {
        n: fmtNumber(b.days_considered),
        min: fmtNumber(b.min_days_required),
        padded: fmtNumber(b.zero_filled_days_excluded),
      }),
    ],
    [t('pulse.anom.flagline'), t('pulse.anom.flaglineValue', { z: b.threshold_z })],
    [t('pulse.anom.direction'), b.direction],
  ];
  if (b.window_from && b.window_to) {
    // Calendar days, not instants: the series is dated (2026-07-09), so rendering a
    // clock time on it would attach a precision the measurement never had.
    facts.push([t('pulse.anom.window'), `${fmtDate(b.window_from, DAY_FMT)} → ${fmtDate(b.window_to, DAY_FMT)}`]);
  }
  const c = data.coverage;
  return (
    <div class="anomaly-baseline">
      <h3 class="anomaly-baseline-h">{t('pulse.anom.baseline')}</h3>
      <dl class="anomaly-facts">
        {facts.map(([k, v]) => (
          <div key={k} class="anomaly-fact">
            <dt>{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>
      {c ? (
        <p class="muted anomaly-coverage">
          {t('pulse.anom.coverage', {
            consented: fmtNumber(c.devs_consented),
            total: fmtNumber(c.devs_total),
            series: fmtNumber(c.devs_with_series),
            malformed: fmtNumber(c.devs_malformed),
            synthetic: fmtNumber(c.reports_synthetic_excluded),
          })}
          {data.as_of ? ` · ${t('pulse.anom.asOf', { date: fmtDate(data.as_of) })}` : ''}
        </p>
      ) : null}
    </div>
  );
}

/** The four no-row worlds, kept apart. Only 'clear' is an all-clear — the others say
 *  the data could not judge, and a thin sample is not innocence. */
const NO_ROW_TITLE: Record<Exclude<AnomalyVerdict, 'flagged'>, string> = {
  'empty-sample': 'pulse.anom.emptyTitle',
  'thin-sample': 'pulse.anom.thinTitle',
  'no-dispersion': 'pulse.anom.noSignalTitle',
  clear: 'pulse.anom.clearTitle',
};

/** LIVE anomaly rail — GET /v1/fleet/anomalies, rendered verbatim with its baseline. */
function AnomalyRail() {
  const [state, setState] = useState<PanelState<AnomaliesDTO>>({ kind: 'loading' });
  const [nonce, setNonce] = useState(0);
  useEffect(() => {
    const ac = new AbortController();
    setState({ kind: 'loading' });
    fetchAnomalies(ac.signal).then(setState).catch(() => {});
    return () => ac.abort();
  }, [nonce]);

  return (
    <section class="panel anomaly-rail" aria-label={t('pulse.anomalies')}>
      <div class="panel-head">
        <h2>{t('pulse.anomalies')}</h2>
        <PreviewPill surface="pulse.anomalies" />
      </div>
      <PanelBody state={state} route={ANOMALIES_ROUTE} onRetry={() => setNonce((n) => n + 1)}>
        {(data) => {
          const verdict = anomalyVerdict(data);
          const points = data.points ?? [];
          return (
            <>
              {verdict === 'flagged' ? (
                <ul class="anomaly-list">
                  {points.map((a) => (
                    <li key={a.t} class="anomaly">
                      <span class="anomaly-z readout mono">{t('pulse.anomalyZ', { z: a.z.toFixed(1) })}</span>
                      {/* The server's derivation, verbatim: what it cost, how it compares to the
                          median day, which statistic judged it, and how many devices reported. */}
                      <span class="anomaly-msg">{a.label}</span>
                      <span class="anomaly-usd readout">{fmtCurrency(a.usd)}</span>
                      <button class="btn-quiet" onClick={() => navigate('spend')} aria-label={`${t('pulse.drill')}: ${a.label}`}>
                        {t('pulse.drill')}
                      </button>
                    </li>
                  ))}
                </ul>
              ) : (
                <div class={`anomaly-none v-${verdict}`} role="status">
                  <strong>{t(NO_ROW_TITLE[verdict])}</strong>
                  {/* The server says WHY there is no row. Rendered verbatim — a paraphrase
                      into "all clear" is the one thing this panel may never do. */}
                  {data.note ? <span class="muted">{data.note}</span> : null}
                </div>
              )}
              <BaselineBlock data={data} />
            </>
          );
        }}
      </PanelBody>
    </section>
  );
}

function NbaCard() {
  const nba = nextBestAction();
  return (
    <section class="panel nba-card" aria-label={t('pulse.nba')}>
      <div class="panel-head">
        <h2>{t('pulse.nba')}</h2>
        <PreviewPill surface="pulse.nba" />
      </div>
      <p class="nba-body">{t('pulse.nbaBody', { method: nba.label, eff: nba.effective.toFixed(2) })}</p>
      <button class="btn-accent" onClick={() => navigate('levers')}>{t('pulse.nbaCta')}</button>
    </section>
  );
}

function ActivityFeed() {
  // Join the shared live SSE channel; it closes when the last consumer unmounts.
  useEffect(() => subscribeLive(), []);
  const now = Date.now();
  // SSE ONLY. No mock fallback: a silent channel renders the empty state, never a
  // fabricated feed (ADR-E1 — see the note in pulse/data.ts). The pill tracks the
  // CONNECTION, so it stays honest both before and after wired.tsx flips this key.
  const connected = liveConnected.value;
  const rows = liveEvents.value;
  return (
    <section class="panel activity-feed" aria-label={t('pulse.activity')}>
      <div class="panel-head">
        <h2>{t('pulse.activity')}</h2>
        {connected ? <span class="live-dot">{t('pulse.spend.live')}</span> : <PreviewPill surface="pulse.activity" />}
      </div>
      {rows.length === 0 ? (
        <p class="muted" role="status">{t('pulse.activityEmpty')}</p>
      ) : (
        <ul class="activity-list">
          {rows.map((e) => (
            <li key={e.seq} class="activity">
              <span class={`activity-tag k-${e.kind}`}>{e.tag}</span>
              <span class="activity-msg">{e.msg}</span>
              <span class="activity-ago mono">{t('pulse.ago', { n: Math.round((now - e.at) / 60000) })}</span>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

export default function Pulse() {
  const ev = evaluation.value;
  const b = burn();
  const rolledMult = useRoll(ev.multiplier, 420, true);
  const rolledSav = useRoll(ev.savingsPct * 100, 420, true);
  const horizon = Math.round(40 * ev.quality);

  return (
    <main class="hub view-pulse">
      <header class="hub-head">
        <div>
          <h1>{t('pulse.title')}</h1>
          <p>{t('pulse.sub')}</p>
        </div>
        <PreviewPill surface="pulse" />
      </header>

      <div class="pulse-grid reveal">
        <section class="panel pulse-bar-panel" aria-label={t('pulse.barLabel')}>
          <div class="panel-head">
            <label class="claim-select">
              {t('claim.label')}
              <select
                value={claim.value}
                onChange={(e) => {
                  claim.value = (e.target as HTMLSelectElement).value as typeof claim.value;
                }}
                aria-label={t('claim.label')}
              >
                <option value="proven">{t('claim.proven')}</option>
                <option value="realistic">{t('claim.realistic')}</option>
                <option value="optimistic">{t('claim.optimistic')}</option>
              </select>
            </label>
            <PreviewPill surface="pulse.spine" />
          </div>
          <ExpandedBar />
          <p class="xbar-hint">{t('pulse.barReadHint')}</p>
        </section>

        <section class="panel vitals" aria-label={t('pulse.vitals')}>
          <div class="panel-head">
            <h2>{t('pulse.vitals')}</h2>
            <PreviewPill surface="pulse.vitals" />
          </div>
          <div class="vitals-grid">
            <Vital label={t('pulse.mult')} value={`×${rolledMult.toFixed(2)}`} cap={t('pulse.multCap')} />
            <Vital label={t('pulse.savings')} value={fmtPercent(Math.round(rolledSav))} />
            {/* E = q/R only adds information when a quality lever lifts q>1; with q=1
                it equals the multiplier, so showing both reads as a duplicate. */}
            {ev.quality > 1.001 && (
              <Vital label={t('pulse.effEff')} value={`×${ev.effectiveEfficiency.toFixed(2)}`} />
            )}
            <Vital label={t('pulse.horizon')} value={t('pulse.horizonValue', { n: horizon })} />
            <Vital
              label={t('pulse.burn')}
              value={t('pulse.burnRunway', { n: b.daysRemaining })}
              cap={`${fmtCurrency(b.spentUsd)} / ${fmtCurrency(b.budgetUsd)}`}
            />
          </div>
          <p class="vitals-note">{t('pulse.demoNote')}</p>
        </section>

        <SpendPanel />
        <NbaCard />
        <AnomalyRail />
        <ActivityFeed />
      </div>
    </main>
  );
}
