// Fleet usage/cost dashboard (VAL-FLEET-030/032). The whole dashboard is backed
// by ONE pre-aggregated GET /v1/fleet/usage response — the SPA NEVER fetches all
// devs to build the roll-up. Every cost is the spine's server-DERIVED figure,
// rendered via Intl.NumberFormat; the SPA does no token→cost math (VAL-FLEET-032).
import { useEffect, useState } from 'preact/hooks';
import { getFleetUsage, getFleetVersions, type FleetVersions, type UsageReport } from '../api.js';
import { formatMoney, formatTokens } from '../detail.types.js';
import { LoadError } from '../components/loaderror.jsx';
import { t } from '../i18n.js';
import { addCatalog } from '../i18n.js';
import { usageCatalog } from '../i18n/usage.js';

// This view's strings ride THIS chunk, not the first-paint catalog (board #15).
// Merged at module eval — before any component below renders.
addCatalog(usageCatalog);

export function UsageView() {
  const [report, setReport] = useState<UsageReport | null>(null);
  const [err, setErr] = useState('');

  function loadReport() {
    setErr('');
    // A SINGLE request backs the dashboard (VAL-FLEET-030). Normalize the
    // nullable roll-up arrays to [] on ingest: the spine emits by_model/
    // top_consumers as null for an empty fleet, and an unguarded .length /
    // .map on null throws and wedges the whole view at "Loading…" (BUG-1).
    // Normalized here so every render path below is null-safe and the empty
    // arrays fall through to their real empty-states.
    getFleetUsage()
      .then((r) => setReport({ ...r, by_model: r.by_model ?? [], top_consumers: r.top_consumers ?? [] }))
      .catch((e) => setErr(String(e)));
  }

  useEffect(() => {
    loadReport();
  }, []);

  return (
    <div class="view-usage" data-view="fleet-usage">
      <h2>{t('usage.title')}</h2>
      {err && report === null && <LoadError onRetry={loadReport} />}
      {report === null && !err && <p class="muted">{t('usage.loading')}</p>}
      {report !== null && (
        <>
          <section class="usage-hero" data-panel="usage-hero">
            <div class="usage-figure">
              <div class="usage-figure-value" data-fleet-total-tokens={report.total_tokens}>
                {formatTokens(report.total_tokens)}
              </div>
              <div class="usage-figure-label muted">{t('usage.total-tokens')}</div>
            </div>
            <div class="usage-figure">
              <div
                class="usage-figure-value"
                data-fleet-cost={report.cost ? String(report.cost.amount) : 'absent'}
                data-fleet-currency={report.cost ? report.cost.currency : ''}
              >
                {formatMoney(report.cost)}
              </div>
              <div class="usage-figure-label muted">{t('usage.derived-cost')}</div>
            </div>
            {report.window && (
              <div class="usage-figure">
                <div class="usage-figure-value usage-window" data-usage-window-from={report.window.from} data-usage-window-to={report.window.to}>
                  {shortDate(report.window.from)} → {shortDate(report.window.to)}
                </div>
                <div class="usage-figure-label muted">{t('usage.reported-window')}</div>
              </div>
            )}
          </section>

          <section class="panel" data-panel="top-consumers">
            <h3>{t('usage.top-consumers')}</h3>
            {report.top_consumers && report.top_consumers.length > 0 ? (
              <div class="table-scroll">
              <table class="usage-table">
                <thead>
                  <tr>
                    <th>{t('usage.th-device')}</th>
                    <th>{t('usage.th-tokens')}</th>
                    <th>{t('usage.th-cost')}</th>
                  </tr>
                </thead>
                <tbody>
                  {report.top_consumers.map((c) => (
                    <tr key={c.dev_id} data-consumer={c.dev_id}>
                      <td>{c.name || c.dev_id}</td>
                      <td data-consumer-tokens={c.total_tokens}>{formatTokens(c.total_tokens)}</td>
                      <td data-consumer-cost={c.cost ? String(c.cost.amount) : 'absent'}>
                        {formatMoney(c.cost)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
              </div>
            ) : (
              <p class="muted" data-consumers-empty>{t('usage.consumers-empty')}</p>
            )}
          </section>

          <VersionsPanel />

          <section class="panel" data-panel="by-model">
            <h3>{t('usage.by-model')}</h3>
            {report.by_model.length > 0 ? (
              <div class="table-scroll">
              <table class="usage-table">
                <thead>
                  <tr>
                    <th>{t('usage.th-model')}</th>
                    <th>{t('usage.th-input')}</th>
                    <th>{t('usage.th-output')}</th>
                    <th>{t('usage.th-total')}</th>
                    <th>{t('usage.th-cost')}</th>
                  </tr>
                </thead>
                <tbody>
                  {report.by_model.map((m) => (
                    <tr key={m.model} data-model={m.model}>
                      <td>{m.model}</td>
                      <td>{formatTokens(m.input_tokens)}</td>
                      <td>{formatTokens(m.output_tokens)}</td>
                      <td>{formatTokens(m.total_tokens)}</td>
                      <td data-model-cost={m.cost ? String(m.cost.amount) : 'absent'}>
                        {formatMoney(m.cost)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
              </div>
            ) : (
              <p class="muted">{t('usage.by-model-empty')}</p>
            )}
          </section>
        </>
      )}
    </div>
  );
}

// VersionsPanel renders the pre-aggregated version-drift histogram (§B versions
// histogram) from ONE GET /v1/fleet/versions call — the SPA never fetches all
// devs to build it. Buckets are server-computed; counts sum to total.
function VersionsPanel() {
  const [vers, setVers] = useState<FleetVersions | null>(null);
  const [err, setErr] = useState('');
  function loadVersions() {
    setErr('');
    getFleetVersions()
      .then((v) => setVers({ ...v, buckets: v.buckets ?? [] })) // null buckets → [] (same BUG-1 class)
      .catch((e) => setErr(String(e)));
  }
  useEffect(() => {
    loadVersions();
  }, []);
  const max = vers ? Math.max(1, ...vers.buckets.map((b) => b.count)) : 1;
  return (
    <section class="panel" data-panel="versions">
      <h3>{t('usage.version-drift')}</h3>
      {err && vers === null && <LoadError onRetry={loadVersions} />}
      {vers === null && !err && <p class="muted">{t('usage.loading-short')}</p>}
      {vers !== null && (
        <div class="table-scroll">
        <table class="usage-table" data-versions-total={vers.total}>
          <thead>
            <tr>
              <th>{t('usage.th-agent')}</th>
              <th>{t('usage.th-cli')}</th>
              <th>{t('usage.th-devices')}</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            {vers.buckets.map((b) => (
              <tr key={b.agent_ver + '|' + b.cli_ver} data-version-bucket={b.agent_ver + '|' + b.cli_ver}>
                <td class="mono">{b.agent_ver || '—'}</td>
                <td class="mono">{b.cli_ver || '—'}</td>
                <td data-bucket-count={b.count}>{b.count}</td>
                <td>
                  <span class="ver-bar" style={{ inlineSize: Math.round((b.count / max) * 100) + '%' }} aria-hidden="true" />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        </div>
      )}
    </section>
  );
}

function shortDate(iso: string): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (isNaN(d.getTime())) return iso;
  try {
    return new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' }).format(d);
  } catch {
    return iso;
  }
}
