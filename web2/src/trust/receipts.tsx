// Savings receipts (Trust §2.6, genius feature) — exportable proof artifacts per
// period/team. PREVIEW until the server-signed receipt endpoint lands, so every
// figure wears a pill and the exported artifact is stamped preview:true (never
// presented as a signed, banked receipt — honesty creed). Export is client-side.
import { Table, type Column } from '../ui/kit.js';
import { PreviewPill } from '../wired.js';
import { t, fmtPercent, fmtCurrency } from '../i18n.js';
import { savingsReceipts, type Receipt } from './preview.js';

function exportReceipt(r: Receipt) {
  const artifact = { preview: true, kind: 'savings-receipt', ...r, note: 'PREVIEW — mock figures, not a server-signed receipt.' };
  const blob = new Blob([JSON.stringify(artifact, null, 2)], { type: 'application/json' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url; a.download = `receipt-${r.id}.json`;
  a.click();
  URL.revokeObjectURL(url);
}

export function Receipts() {
  const rows = savingsReceipts();
  const columns: Column<Receipt>[] = [
    { id: 'period', header: t('trust.rcpt.colPeriod'), sortValue: (r) => r.period, cell: (r) => <span class="mono">{r.period}</span> },
    { id: 'team', header: t('trust.rcpt.colTeam'), sortValue: (r) => r.team, cell: (r) => r.team },
    { id: 'pct', header: t('trust.rcpt.colSavings'), align: 'end', sortValue: (r) => r.savingsPct, cell: (r) => <span class="readout">{fmtPercent(Math.round(r.savingsPct * 100))}</span> },
    { id: 'usd', header: t('trust.rcpt.colUsd'), align: 'end', sortValue: (r) => r.savingsUsd, cell: (r) => <span class="readout">{fmtCurrency(r.savingsUsd)}</span> },
    { id: 'methods', header: t('trust.rcpt.colMethods'), align: 'end', sortValue: (r) => r.methods, cell: (r) => <span class="readout">{r.methods}</span> },
    { id: 'export', header: '', cell: (r) => <button type="button" class="kit-btn-ghost" onClick={() => exportReceipt(r)}>{t('trust.rcpt.export')}</button> },
  ];
  return (
    <section class="panel trust-receipts" aria-labelledby="trust-rcpt-h">
      <div class="panel-head">
        <h2 id="trust-rcpt-h">{t('trust.rcpt.title')}</h2>
        <PreviewPill surface="trust.receipts" />
      </div>
      <p class="trust-note">{t('trust.rcpt.sub')}</p>
      <Table columns={columns} rows={rows} rowKey={(r) => r.id} caption={t('trust.rcpt.title')} initialSort={{ col: 'period', dir: 'desc' }} />
    </section>
  );
}
