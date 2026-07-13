// Spend-per-day panel (spend.perday) — bound to the MEASURED org series,
// GET /v1/fleet/usage/daily (internal/server/measured.go).
//
// WHAT THIS PANEL REPLACED, and why it had to go: the old render drew mock dollars
// inside a "cohort p25–p75 band" that was literally usd×0.72 … usd×1.28 — a
// confidence interval derived from the single number it claimed to bracket, about a
// cohort nobody sampled. It looked like statistics. It was decoration.
//
// Two honesty rules the shape of the response forces on this render:
//   1. COVERAGE IS PART OF THE FIGURE. The server says how many devices consented,
//      how many produced a usable series, how many were dropped as malformed, and
//      how many synthetic (fixture) rows were excluded from the money. A spend chart
//      whose sample the viewer cannot see is a chart they cannot judge — so the
//      stamp renders on every state, including the empty ones.
//   2. A ZERO-FILLED DAY IS PADDING, NOT A $0 TROUGH. The engine pads the window to
//      keep the x-axis stable. Drawn as a solid zero it invites "what happened
//      Saturday?" about a day nobody measured — so it renders as a break in the line
//      plus a hollow ring (LineSeries.gaps), and the legend says what that means.
import { useEffect, useState } from 'preact/hooks';
import { LineChart } from '../ui/kit.js';
import { EmptyState } from '../ui/emptystate.js';
import { PanelBody } from '../ui/panelstate.js';
import {
  fetchFleetDaily,
  daysInWindow,
  FLEET_DAILY_ROUTE,
  type FleetDailyDTO,
  type DailyCoverage,
  type PanelState,
} from './data.js';
import { t, fmtCurrency, fmtNumber } from '../i18n.js';

/** The sample behind the number. Rendered under every state — a chart with no
 *  visible sample is a chart nobody can check. A response with no coverage ledger
 *  SAYS so rather than implying full coverage by silence. */
function Coverage({ cov }: { cov?: DailyCoverage }) {
  if (!cov) return <p class="muted">{t('spend.perDay.noCoverage')}</p>;
  return (
    <p class="muted spend-coverage">
      {t('spend.perDay.coverage', {
        consented: fmtNumber(cov.devs_consented),
        total: fmtNumber(cov.devs_total),
        series: fmtNumber(cov.devs_with_series),
      })}
      {cov.devs_malformed > 0
        ? ' ' +
          (cov.devs_malformed === 1
            ? t('spend.perDay.malformed1')
            : t('spend.perDay.malformed', { n: fmtNumber(cov.devs_malformed) }))
        : ''}
      {cov.reports_synthetic_excluded > 0
        ? ' ' +
          (cov.reports_synthetic_excluded === 1
            ? t('spend.perDay.syntheticOne')
            : t('spend.perDay.synthetic', { n: fmtNumber(cov.reports_synthetic_excluded) }))
        : ''}
    </p>
  );
}

export interface PerDayPanelProps {
  /** The time-machine window, as ISO days (inclusive). The measured series has its
   *  own span, so the window is applied by DATE — never by index. */
  from: string;
  to: string;
}

export function PerDayPanel({ from, to }: PerDayPanelProps) {
  const [state, setState] = useState<PanelState<FleetDailyDTO>>({ kind: 'loading' });
  const [nonce, setNonce] = useState(0);

  useEffect(() => {
    const ac = new AbortController();
    setState({ kind: 'loading' });
    fetchFleetDaily(ac.signal).then(setState).catch(() => {});
    return () => ac.abort();
  }, [nonce]);

  const retry = () => setNonce((n) => n + 1);

  return (
    <PanelBody state={state} route={FLEET_DAILY_ROUTE} onRetry={retry}>
      {(data) => {
        const all = data.days ?? [];
        const cov = data.coverage;

        // Nothing measured at all: say why (the coverage line IS the why), never draw
        // a flat line at zero.
        if (all.length === 0) {
          return (
            <>
              <EmptyState live icon="◷" title={t('spend.perDay.emptyTitle')} body={t('spend.perDay.emptyBody')} />
              <Coverage cov={cov} />
            </>
          );
        }

        const win = daysInWindow(all, from, to);
        const outside = all.length - win.length;

        // Measured days exist, but none inside the scrubber's window. That is a fact
        // about the WINDOW, not about the fleet — and collapsing the two would read as
        // "the fleet spent nothing".
        if (win.length === 0) {
          return (
            <>
              <EmptyState
                live
                icon="◷"
                title={t('spend.perDay.windowEmptyTitle')}
                body={t('spend.perDay.windowEmptyBody', {
                  n: fmtNumber(all.length),
                  first: all[0].date,
                  last: all[all.length - 1].date,
                })}
              />
              <Coverage cov={cov} />
            </>
          );
        }

        const values = win.map((d) => d.cost_usd);
        const gaps = win.map((d) => !!d.zero_filled);
        const labels = win.map((d) => d.date.slice(5)); // MM-DD
        const padded = gaps.filter(Boolean).length;

        return (
          <>
            <LineChart
              series={[{ label: t('spend.perDay'), values, gaps, color: 'var(--sec-3)' }]}
              xLabels={labels}
              fmtY={(v) => fmtCurrency(v)}
              fmtTipX={(i) => win[i].date}
              ariaLabel={t('spend.perDay')}
            />
            {padded > 0 ? <p class="muted">{t('spend.perDay.padded', { n: fmtNumber(padded) })}</p> : null}
            {outside > 0 ? (
              <p class="muted">
                {outside === 1 ? t('spend.perDay.outside1') : t('spend.perDay.outside', { n: fmtNumber(outside) })}
              </p>
            ) : null}
            <Coverage cov={cov} />
          </>
        );
      }}
    </PanelBody>
  );
}
