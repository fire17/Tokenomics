// The anomaly rail — LIVE against GET /v1/fleet/anomalies (internal/server/anomaly.go,
// commit bc23021). Self-contained panel: the view mounts <AnomalyRail /> and nothing else.
//
// AN ANOMALY IS AN ACCUSATION. A flagged day sends someone to interrogate an engineer
// about a spike, so this panel obeys two rules the mock rail it replaces could not:
//
//  1. IT SHOWS ITS BASELINE. The server states the statistic (median + MAD, or the
//     mean-absolute-deviation fallback when the MAD is exactly zero), the median, the
//     dispersion, the σ-equivalent, the flag line, the direction and the sample size.
//     All of it renders beneath the rows. A z-score whose baseline the reader cannot
//     see is a number they cannot argue with.
//  2. NO ROWS IS NOT AN ALL-CLEAR. The server distinguishes four no-row worlds and so
//     does this panel: nothing was measured · the sample is too thin for a median/MAD
//     baseline · the sample has zero spread (nothing is judgeable) · and the one honest
//     all-clear (a real baseline, a real sample, no day cleared the bar). Only the last
//     one says so. The old rail rendered "No anomalies flagged" over all four.
import { useEffect, useState } from 'preact/hooks';
import { PanelBody } from '../ui/panelstate.js';
import { type PanelState } from '../api.js';
import { PreviewPill } from '../wired.js';
import { navigate } from '../router.js';
import {
  fetchAnomalies, anomalyVerdict, baselineComputed, ANOMALIES_ROUTE,
  type AnomaliesDTO, type AnomalyVerdict,
} from './data.js';
import { t, fmtNumber, fmtCurrency, fmtDate } from '../i18n.js';

/** The baseline window is a range of CALENDAR DAYS (the server sends 2026-07-09), so it
 *  renders without a clock time it never measured. */
const DAY_FMT: Intl.DateTimeFormatOptions = { year: 'numeric', month: 'short', day: 'numeric' };

/** The dispersion statistic, named. An unrecognized kind renders the server's own word
 *  rather than a guess — forward-tolerance, not invention. */
function kindLabel(kind: string): string {
  if (kind === 'mad') return t('pulse.anom.kind.mad');
  if (kind === 'mean_abs_dev') return t('pulse.anom.kind.meanad');
  if (kind === 'none') return t('pulse.anom.kind.none');
  return kind;
}

/** The STATED baseline. Every z above it is (usd − median) / σ-equivalent; figures the
 *  server never computed (a sample below the minimum) render as "not computed" — never
 *  as $0.00, which would invent a measurement nobody made. */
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

/** The four no-row worlds, kept apart. Only 'clear' is an all-clear — the others say the
 *  data could not judge, and a thin sample is not innocence. */
const NO_ROW_TITLE: Record<Exclude<AnomalyVerdict, 'flagged'>, string> = {
  'empty-sample': 'pulse.anom.emptyTitle',
  'thin-sample': 'pulse.anom.thinTitle',
  'no-dispersion': 'pulse.anom.noSignalTitle',
  clear: 'pulse.anom.clearTitle',
};

/** LIVE anomaly rail. Mount with <AnomalyRail /> — it owns its own section, head and
 *  preview pill (the pill vanishes on its own the moment wired.tsx flips the key). */
export function AnomalyRail() {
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
                      {/* The server's derivation, verbatim: what the day cost, how it compares
                          to the median measured day, which statistic judged it, over what
                          sample, and how many devices contributed — because the commonest
                          innocent explanation for a spike is that more devices reported. */}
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
                  {/* The server says WHY there is no row. Verbatim — paraphrasing any of the
                      four into "all clear" is the one thing this panel may never do. */}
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
