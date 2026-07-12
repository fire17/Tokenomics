// Pulse — the command deck (FRONTEND-V2-DESIGN.md §2.1). One glance = fleet state:
// the expanded Platonic bar (with claim toggle + opt↔proven reach), the vitals
// instrument cluster, a LIVE fleet-spend sparkline (verbatim server data +
// coverage stamp), the anomaly rail, the Next-Best-Action card, and the fleet
// activity feed. Live figures render verbatim; every mock surface wears a pill.
import { useEffect, useRef, useState } from 'preact/hooks';
import { evaluation, claim } from '../store.js';
import { ExpandedBar } from '../bar/spine.js';
import { PreviewPill } from '../wired.js';
import { navigate } from '../router.js';
import { Sparkline } from '../pulse/sparkline.js';
import { fetchSpend, burn, anomalyRail, nextBestAction, recentActivity, type SpendState } from '../pulse/data.js';
import { liveEvents, liveConnected, subscribeLive } from '../live.js';
import { t, fmtNumber, fmtPercent, fmtCurrency, fmtDate } from '../i18n.js';

const reducedMotion = () =>
  typeof matchMedia !== 'undefined' && matchMedia('(prefers-reduced-motion: reduce)').matches;

/** Roll a readout from its previous value to `target` over ~400ms (the spec's
 *  "number rolls"). Honors prefers-reduced-motion → jumps to the final value. */
function useCountUp(target: number, ms = 420): number {
  const [v, setV] = useState(0);
  const from = useRef(0);
  useEffect(() => {
    const start = from.current;
    if (reducedMotion()) {
      setV(target);
      from.current = target;
      return;
    }
    let raf = 0;
    const t0 = performance.now();
    const tick = (now: number) => {
      const k = Math.min(1, (now - t0) / ms);
      const e = k * k * (3 - 2 * k); // smoothstep
      setV(start + (target - start) * e);
      if (k < 1) raf = requestAnimationFrame(tick);
      else from.current = target;
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [target, ms]);
  return v;
}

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

function AnomalyRail() {
  const points = anomalyRail();
  return (
    <section class="panel anomaly-rail" aria-label={t('pulse.anomalies')}>
      <div class="panel-head">
        <h2>{t('pulse.anomalies')}</h2>
        <PreviewPill surface="pulse.anomalies" />
      </div>
      {points.length === 0 ? (
        <p class="muted">{t('pulse.anomaliesEmpty')}</p>
      ) : (
        <ul class="anomaly-list">
          {points.map((a) => (
            <li key={a.t} class="anomaly">
              <span class="anomaly-z readout mono">{t('pulse.anomalyZ', { z: a.z.toFixed(1) })}</span>
              <span class="anomaly-msg">{a.label}</span>
              <span class="anomaly-usd readout">{fmtCurrency(a.usd)}</span>
              <button class="btn-quiet" onClick={() => navigate('spend')} aria-label={`${t('pulse.drill')}: ${a.label}`}>
                {t('pulse.drill')}
              </button>
            </li>
          ))}
        </ul>
      )}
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
  const live = liveConnected.value && liveEvents.value.length > 0;
  const rows = live ? liveEvents.value : recentActivity(now);
  return (
    <section class="panel activity-feed" aria-label={t('pulse.activity')}>
      <div class="panel-head">
        <h2>{t('pulse.activity')}</h2>
        {live ? <span class="live-dot">{t('pulse.spend.live')}</span> : <PreviewPill surface="pulse.activity" />}
      </div>
      {rows.length === 0 ? (
        <p class="muted">{t('pulse.activityEmpty')}</p>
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
  const rolledMult = useCountUp(ev.multiplier);
  const rolledSav = useCountUp(ev.savingsPct * 100);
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
