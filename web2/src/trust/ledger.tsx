// Provenance ledger (Trust §2.6.3): every claimed number → its evidence. Each
// catalog method is a row whose claimed multiplier opens a ProvenancePopover with
// the formula, the sections it touches, its proven/realistic/optimistic band, and
// its verified-vs-assumed mark. The honest headline: nothing is 'measured' yet.
import { Table, type Column, ProvenancePopover } from '../ui/kit.js';
import { PreviewPill } from '../wired.js';
import { t } from '../i18n.js';
import { provenanceLedger, type LedgerRow } from './preview.js';

const fx = (n: number) => `×${n.toFixed(2)}`;

export function ProvenanceLedger() {
  const rows = provenanceLedger();
  const columns: Column<LedgerRow>[] = [
    { id: 'label', header: t('trust.ledger.colMethod'), sortValue: (r) => r.label,
      cell: (r) => <span><span class="trust-led-label">{r.label}</span> <span class="mono trust-led-id">{r.id}</span></span> },
    { id: 'plane', header: t('trust.ledger.colPlane'), sortValue: (r) => r.plane,
      cell: (r) => <span class={`trust-plane plane-${r.plane}`}>{t(`plane.${r.plane}`)}</span> },
    { id: 'touches', header: t('trust.ledger.colTouches'),
      cell: (r) => <span class="trust-led-touch">{r.sections.length ? r.sections.join(', ') : t('levers.card.wholeBar')}</span> },
    { id: 'mult', header: t('trust.ledger.colClaim'), align: 'end', sortValue: (r) => r.mult,
      cell: (r) => (
        <span class="trust-led-claim">
          <span class="readout">{fx(r.mult)}</span>
          <ProvenancePopover
            label={r.label} value={fx(r.mult)} provenance={r.provenance}
            formula="E = q / R  (realistic band, population-default bar)"
            inputs={r.sections.length ? [{ label: t('trust.ledger.colTouches'), value: r.sections.join(', ') }] : [{ label: t('trust.ledger.colTouches'), value: t('levers.card.wholeBar') }]}
            band={{ proven: fx(r.band.proven), realistic: fx(r.band.realistic), optimistic: fx(r.band.optimistic) }}
          />
        </span>
      ) },
    { id: 'prov', header: t('trust.ledger.colProv'), sortValue: (r) => r.provenance,
      cell: (r) => <span class={`trust-prov-mark prov-${r.provenance}`}>{t(`kit.prov.${r.provenance}`)}</span> },
  ];
  return (
    <section class="panel trust-ledger" aria-labelledby="trust-ledger-h">
      <div class="panel-head">
        <h2 id="trust-ledger-h">{t('trust.ledger.title')}</h2>
        <PreviewPill surface="trust.ledger" />
      </div>
      <p class="trust-note">{t('trust.ledger.sub')}</p>
      <Table
        columns={columns} rows={rows} rowKey={(r) => r.id} caption={t('trust.ledger.title')}
        searchText={(r) => `${r.label} ${r.plane} ${r.provenance}`} filterPlaceholder={t('trust.ledger.filter')}
        initialSort={{ col: 'mult', dir: 'desc' }}
      />
    </section>
  );
}
