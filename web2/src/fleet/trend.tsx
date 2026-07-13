// Per-device usage trend (fleet.trend) — bound to GET /v1/devs/{id}/usage/daily
// (internal/server/measured.go). Structure mirrors fleet/compliance.tsx: apiGetPanel
// + PanelState + PanelBody, one route constant, all copy through t().
//
// WHAT THIS PANEL REPLACED: a seeded LCG in fleet/data.ts that hashed the device id
// and emitted 14 pseudo-random values as "the device's usage trend" — the single most
// dishonest render in the v2 SPA, because it was deterministic enough to look real
// across reloads and detailed enough to look measured. It is deleted, not kept as a
// fallback.
//
// The three states this route can honestly report, and what each MUST NOT become:
//   consented:false  → NOT DERIVABLE. Never a flat zero line: "no usage consent" and
//                      "this engineer did no work" are opposite claims, and only the
//                      first one is true.
//   note + no days   → the device reported a series the server REFUSED to coerce
//                      (malformed shape) — say that, in the server's own words.
//   days             → measured. zero_filled days are engine PADDING, drawn as breaks
//                      + hollow rings (LineSeries.gaps), never as $0/0-token troughs.
import { useEffect, useState } from 'preact/hooks';
import { LineChart } from '../ui/kit.js';
import { EmptyState } from '../ui/emptystate.js';
import { PanelBody } from '../ui/panelstate.js';
import { fetchDevDaily, DEV_DAILY_ROUTE, type DevDailyDTO, type PanelState } from './data.js';
import { t, fmtNumber } from '../i18n.js';

/** The count of fixture/dev-seam rows the server excluded from this device's money
 *  and trend figures. Disclosed, never silently dropped (VAL-RCPT-008). */
function SyntheticNote({ n }: { n?: number }) {
  if (!n) return null;
  const copy = n === 1 ? t('fleet.trend.syntheticOne') : t('fleet.trend.synthetic', { n: fmtNumber(n) });
  return <p class="muted">{copy}</p>;
}

export interface TrendPanelProps {
  devId: string;
}

export function TrendPanel({ devId }: TrendPanelProps) {
  const [state, setState] = useState<PanelState<DevDailyDTO>>({ kind: 'loading' });
  const [nonce, setNonce] = useState(0);

  useEffect(() => {
    const ac = new AbortController();
    setState({ kind: 'loading' });
    fetchDevDaily(devId, ac.signal).then(setState).catch(() => {});
    return () => ac.abort();
  }, [devId, nonce]);

  const retry = () => setNonce((n) => n + 1);

  return (
    <PanelBody state={state} route={DEV_DAILY_ROUTE} onRetry={retry}>
      {(data) => {
        // ABSENT, NOT ZERO. The device has a trend; we are simply not permitted to
        // derive it. The disclosure names the missing scope so the reader knows the
        // fix is consent, not a redeploy.
        if (data.consented === false) {
          return (
            <>
              <EmptyState
                live
                icon="⃠"
                title={t('fleet.trend.noConsentTitle')}
                body={t('fleet.trend.noConsentBody')}
              />
              {data.note ? <p class="muted mono">{data.note}</p> : null}
            </>
          );
        }

        const days = data.days ?? [];

        // Consented, but nothing usable arrived. The server's note (when present) says
        // exactly why — a refused non-conforming series reads very differently from
        // "hasn't reported yet", and flattening the two would hide a data-quality bug.
        if (days.length === 0) {
          return (
            <>
              <EmptyState
                live
                icon="◷"
                title={data.note ? t('fleet.trend.droppedTitle') : t('fleet.trend.emptyTitle')}
                body={data.note ? t('fleet.trend.droppedBody') : t('fleet.trend.emptyBody')}
              />
              {data.note ? <p class="muted mono">{data.note}</p> : null}
              <SyntheticNote n={data.reports_synthetic_excluded} />
            </>
          );
        }

        const values = days.map((d) => d.tokens);
        const gaps = days.map((d) => !!d.zero_filled);
        const labels = days.map((d) => d.date.slice(5)); // MM-DD
        const padded = gaps.filter(Boolean).length;

        return (
          <>
            <LineChart
              series={[{ label: t('fleet.trend'), values, gaps, color: 'var(--sec-2)' }]}
              xLabels={labels}
              height={140}
              fmtY={(v) => fmtNumber(v)}
              fmtTipX={(i) => days[i].date}
              ariaLabel={t('fleet.trend')}
            />
            {padded > 0 ? <p class="muted">{t('fleet.trend.padded', { n: fmtNumber(padded) })}</p> : null}
            <SyntheticNote n={data.reports_synthetic_excluded} />
          </>
        );
      }}
    </PanelBody>
  );
}
