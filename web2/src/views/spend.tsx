// Spend — the understanding hub (FRONTEND-V2-DESIGN.md §2.2). A LIVE tokens/day
// series (verbatim from the timeseries route), plus dollars/day + cohort band,
// tokens-by-section, an avoidable-spend Pareto, and unit economics — every mock
// surface preview-pilled. The time-machine scrubber windows all the preview panels
// and re-flows the chrome bar-spine over the chosen range (the signature moment).
import { useEffect, useState } from 'preact/hooks';
import { LineChart, StackedBars, Pareto } from '../ui/chart.js';
import { StatInstrument } from '../ui/stat.js';
import { EmptyState } from '../ui/emptystate.js';
import { PreviewPill } from '../wired.js';
import { spineMix } from '../store.js';
import { TimeMachine } from '../spend/scrubber.js';
import {
  fetchSpend,
  type SpendState,
  dayLabels,
  DAYS,
  windowMix,
  windowStacks,
  windowPareto,
  windowUnitEcon,
  windowSpendLine,
} from '../spend/data.js';
import { t, fmtNumber, fmtCurrency, fmtDate } from '../i18n.js';

/** LIVE tokens/day (verbatim server data — no preview pill; coverage-stamped). */
function LiveTokens() {
  const [st, setSt] = useState<SpendState>({ kind: 'loading' });
  const [nonce, setNonce] = useState(0);
  useEffect(() => {
    const ac = new AbortController();
    fetchSpend(ac.signal)
      .then(setSt)
      .catch(() => {});
    return () => ac.abort();
  }, [nonce]);

  return (
    <section class="panel" aria-label={t('spend.live')}>
      <div class="panel-head">
        <h2>{t('spend.live')}</h2>
        <span class="live-dot">{t('spend.liveTag')}</span>
      </div>
      {st.kind === 'loading' && <p class="muted" role="status">{t('spend.loading')}</p>}
      {st.kind === 'ok' && (
        <div>
          <LineChart
            series={[{ label: t('spend.live'), values: st.points, color: 'var(--sec-2)' }]}
            xLabels={st.labels.map((l) => l.slice(5, 10))}
            fmtY={(v) => fmtNumber(v)}
            ariaLabel={t('spend.live')}
          />
          <p class="muted readout">
            {t('spend.coverage', { status: st.coverage.status })}
            {st.coverage.since ? t('spend.since', { date: fmtDate(st.coverage.since) }) : ''}
          </p>
        </div>
      )}
      {st.kind === 'empty' && <EmptyState live icon="◷" title={t('spend.emptyTitle')} body={t('spend.emptyBody')} />}
      {st.kind === 'error' && (
        <EmptyState
          live
          icon="⚠"
          title={t('spend.unavailTitle')}
          body={t('spend.unavailBody')}
          action={<button type="button" class="btn-quiet" onClick={() => setNonce((n) => n + 1)}>{t('spend.retry')}</button>}
        />
      )}
    </section>
  );
}

export default function Spend() {
  const [win, setWin] = useState<[number, number]>([0, DAYS - 1]);
  const [i0, i1] = win;

  // Publish the windowed section mix to the chrome spine; clear on unmount so
  // every other hub shows the default population bar.
  useEffect(() => {
    spineMix.value = { src: 'spend', mix: windowMix(i0, i1) };
    return () => {
      spineMix.value = null;
    };
  }, [i0, i1]);

  const line = windowSpendLine(i0, i1);
  const stacks = windowStacks(i0, i1);
  const pareto = windowPareto(i0, i1);
  const ue = windowUnitEcon(i0, i1);

  return (
    <main class="hub view-spend reveal">
      <header class="hub-head">
        <div>
          <h1>{t('spend.title')}</h1>
          <p>{t('spend.sub')}</p>
        </div>
        <PreviewPill surface="spend" />
      </header>

      <section class="panel">
        <div class="panel-head">
          <h2>{t('spend.tm.title')}</h2>
          <span class="tm-window readout">
            {fmtDate(dayLabels[i0])} – {fmtDate(dayLabels[i1])} · {(i1 - i0 + 1) === 1 ? t('spend.day') : t('spend.days', { n: i1 - i0 + 1 })}
          </span>
        </div>
        <TimeMachine i0={i0} i1={i1} labels={dayLabels} onChange={(a, b) => setWin([a, b])} />
        <p class="muted">{t('spend.tm.hint')}</p>
      </section>

      <LiveTokens />

      <div class="spend-grid">
        <section class="panel">
          <div class="panel-head">
            <h2>{t('spend.perDay')}</h2>
            <PreviewPill surface="spend.perday" />
          </div>
          <LineChart
            series={[{ label: t('spend.perDay'), values: line.values, band: line.band, color: 'var(--sec-3)' }]}
            xLabels={line.labels}
            fmtY={(v) => fmtCurrency(v)}
            ariaLabel={t('spend.perDay')}
          />
          <p class="muted">{t('spend.cohortNote')}</p>
        </section>

        <section class="panel">
          <div class="panel-head">
            <h2>{t('spend.bySection')}</h2>
            <PreviewPill surface="spend.sections" />
          </div>
          <StackedBars groups={stacks} fmtY={(v) => fmtNumber(v)} ariaLabel={t('spend.bySection')} />
        </section>

        <section class="panel">
          <div class="panel-head">
            <h2>{t('spend.pareto')}</h2>
            <PreviewPill surface="spend.pareto" />
          </div>
          <Pareto items={pareto} fmtY={(v) => fmtCurrency(v)} ariaLabel={t('spend.pareto')} />
          <p class="muted">{t('spend.paretoNote')}</p>
        </section>

        <section class="panel">
          <div class="panel-head">
            <h2>{t('spend.unit')}</h2>
            <PreviewPill surface="spend.unit" />
          </div>
          <div class="unit-grid">
            <StatInstrument label={t('spend.perM')} value={fmtCurrency(ue.perMillion)} caption={t('spend.perMcap')} />
            <StatInstrument label={t('spend.perSession')} value={fmtCurrency(ue.perSession)} caption={t('spend.perSessionCap')} />
            <StatInstrument label={t('spend.perActiveDay')} value={fmtCurrency(ue.perActiveDay)} caption={ue.days === 1 ? t('spend.day') : t('spend.days', { n: ue.days })} />
          </div>
        </section>
      </div>
    </main>
  );
}
