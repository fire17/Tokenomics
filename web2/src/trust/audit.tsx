// Audit-as-story (Trust §2.6.2) — the LIVE hash-chained, tamper-evident log. A
// verify pass re-walks the chain server-side and reports the first broken seq; the
// ribbon states the chain's integrity at a glance. The rows are the kit Table
// (client-side filter — the API pages but does not field-filter, stated honestly).
// Export: NDJSON is the real server endpoint (verbatim, byte-verifiable); CSV is
// generated client-side from the loaded page.
import { useState, useEffect } from 'preact/hooks';
import { Table, type Column, EmptyState, pushToast } from '../ui/kit.js';
import { t, fmtDate } from '../i18n.js';
import { fetchAudit, verifyChain, AUDIT_EXPORT_URL, GENESIS, type AuditEntry, type AuditState, type VerifyResult } from './live.js';

const short = (h: string) => (h === GENESIS ? GENESIS : h.slice(0, 10));

function csvCell(v: string | number): string {
  const s = String(v);
  return /[",\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
}
function downloadCsv(entries: AuditEntry[]) {
  const head = ['seq', 'at', 'actor', 'role', 'action', 'target', 'prev_hash', 'entry_hash'];
  const lines = entries.map((e) => [e.seq, e.at, e.actor, e.role, e.action, e.target, e.prev_hash, e.entry_hash].map(csvCell).join(','));
  const blob = new Blob([[head.join(','), ...lines].join('\n')], { type: 'text/csv' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url; a.download = 'audit-export.csv';
  a.click();
  URL.revokeObjectURL(url);
}

export function AuditStory() {
  const [state, setState] = useState<AuditState>({ kind: 'loading' });
  const [nonce, setNonce] = useState(0);
  const [verify, setVerify] = useState<VerifyResult | null>(null);
  const [verifyErr, setVerifyErr] = useState<number | null>(null);
  const [verifying, setVerifying] = useState(false);

  useEffect(() => {
    const ac = new AbortController();
    setState({ kind: 'loading' });
    fetchAudit(200, ac.signal).then(setState).catch(() => {});
    return () => ac.abort();
  }, [nonce]);

  async function runVerify() {
    setVerifying(true);
    setVerifyErr(null);
    try {
      const r = await verifyChain();
      if (r.ok) {
        setVerify(r.data);
        pushToast({ title: r.data.ok ? t('trust.audit.intact') : t('trust.audit.broken', { seq: r.data.broken_at }), tone: r.data.ok ? 'success' : 'error' });
      } else {
        setVerify(null);
        setVerifyErr(r.status);
        pushToast({ title: r.status === 403 ? t('trust.audit.forbidden') : t('trust.audit.error'), tone: 'error' });
      }
    } finally {
      setVerifying(false);
    }
  }

  if (state.kind === 'loading') return <section class="panel trust-audit"><Head /><p class="trust-muted" role="status">{t('trust.audit.loading')}</p></section>;
  if (state.kind === 'error') {
    const msg = state.status === 403 ? t('trust.audit.forbidden') : state.status === 401 ? t('trust.signin') : t('trust.audit.error');
    return (
      <section class="panel trust-audit"><Head />
        <EmptyState icon="⚠" title={msg} variant="error" action={state.status !== 403 ? <button type="button" class="tt-btn" onClick={() => setNonce((n) => n + 1)}>{t('trust.retry')}</button> : undefined} />
      </section>
    );
  }

  const entries = [...state.entries].sort((a, b) => b.seq - a.seq); // newest-first
  const head = entries[0];

  const columns: Column<AuditEntry>[] = [
    { id: 'seq', header: t('trust.audit.colSeq'), align: 'end', sortValue: (e) => e.seq, cell: (e) => <span class="readout mono">{e.seq}</span> },
    { id: 'at', header: t('trust.audit.colAt'), sortValue: (e) => e.at, cell: (e) => fmtDate(e.at) },
    { id: 'actor', header: t('trust.audit.colActor'), sortValue: (e) => e.actor, cell: (e) => <span class="mono">{e.actor || '—'}</span> },
    { id: 'role', header: t('trust.audit.colRole'), sortValue: (e) => e.role, cell: (e) => <span class="trust-role-chip">{e.role || '—'}</span> },
    { id: 'action', header: t('trust.audit.colAction'), sortValue: (e) => e.action,
      cell: (e) => e.detail?.alert
        ? <span class="trust-audit-alert" aria-label={t('trust.audit.alertRow', { action: e.action })}><span class="trust-audit-alert-mark" aria-hidden="true">▲ </span>{e.action}</span>
        : <span>{e.action}</span> },
    { id: 'target', header: t('trust.audit.colTarget'), cell: (e) => <span class="mono">{e.target || '—'}</span> },
    { id: 'hash', header: t('trust.audit.colHash'), cell: (e) => <span class="mono trust-hash" title={e.entry_hash}>{short(e.entry_hash)}</span> },
  ];

  return (
    <section class="panel trust-audit" aria-labelledby="trust-audit-h">
      <Head />
      <div class="trust-chain-ribbon" role="img" aria-label={t('trust.audit.ribbonAria', { n: state.count })}>
        <span class="trust-chip trust-chip-genesis">{GENESIS}</span>
        <span class="trust-chain-link" aria-hidden="true">→</span>
        <span class="trust-chip">{t('trust.audit.nEntries', { n: state.count })}</span>
        <span class="trust-chain-link" aria-hidden="true">→</span>
        <span class="trust-chip trust-chip-head mono" title={head?.entry_hash}>{head ? short(head.entry_hash) : '—'}</span>
      </div>
      <div class="trust-audit-actions">
        <button type="button" class="tt-btn" disabled={verifying} onClick={runVerify}>{verifying ? t('trust.audit.verifying') : t('trust.audit.verify')}</button>
        <a class="tt-btn" href={AUDIT_EXPORT_URL} download="audit-export.ndjson">{t('trust.audit.ndjson')}</a>
        <button type="button" class="tt-btn" onClick={() => downloadCsv(entries)}>{t('trust.audit.csv')}</button>
      </div>
      {verify || verifyErr != null ? (
        <p role="status" class={`trust-verify-badge ${verify ? (verify.ok ? 'is-ok' : 'is-broken') : 'is-broken'}`}>
          {verify
            ? verify.ok
              ? verify.count === 0
                ? t('trust.audit.empty')
                : `${t('trust.audit.intact')} — ${t('trust.audit.nEntries', { n: verify.count })}`
              : t('trust.audit.broken', { seq: verify.broken_at })
            : verifyErr === 403
              ? t('trust.audit.forbidden')
              : t('trust.audit.error')}
        </p>
      ) : null}
      {entries.length === 0 ? (
        <EmptyState icon="◫" title={t('trust.audit.empty')} body={t('trust.audit.emptyBody')} live />
      ) : (
        <Table columns={columns} rows={entries} rowKey={(e) => String(e.seq)} caption={t('trust.audit.title')}
          searchText={(e) => `${e.actor} ${e.action} ${e.target} ${e.role}`} filterPlaceholder={t('trust.audit.filter')}
          initialSort={{ col: 'seq', dir: 'desc' }} />
      )}
      <p class="trust-note">{t('trust.audit.filterNote')}</p>
    </section>
  );
}

function Head() {
  return (
    <div class="panel-head">
      <h2 id="trust-audit-h">{t('trust.audit.title')}</h2>
      <span class="trust-live-dot" title={t('trust.audit.liveTip')}>{t('trust.live')}</span>
    </div>
  );
}
