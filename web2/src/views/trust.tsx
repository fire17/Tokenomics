// Trust hub (FRONTEND-V2-DESIGN.md §2.6) — verifying & governing. Four surfaces
// behind kit Tabs: the LIVE approvals inbox, the LIVE audit-as-story (hash-chain +
// verify + export), the provenance ledger (every claimed number → its evidence),
// and preview savings receipts. Toasts host here (one hub mounts at a time).
import { useState, useEffect } from 'preact/hooks';
import { Tabs, ToastHost } from '../ui/kit.js';
import { registerCommands } from '../ui/palette.js';
import { t } from '../i18n.js';
import { ApprovalsInbox } from '../trust/approvals.js';
import { AuditStory } from '../trust/audit.js';
import { ProvenanceLedger } from '../trust/ledger.js';
import { Receipts } from '../trust/receipts.js';

export default function Trust() {
  const [tab, setTab] = useState('approvals');
  useEffect(() => registerCommands([
    { id: 'trust.approvals', label: t('trust.tab.approvals'), kind: t('trust.title'), action: () => setTab('approvals') },
    { id: 'trust.audit', label: t('trust.tab.audit'), kind: t('trust.title'), action: () => setTab('audit') },
    { id: 'trust.ledger', label: t('trust.tab.ledger'), kind: t('trust.title'), action: () => setTab('ledger') },
    { id: 'trust.receipts', label: t('trust.tab.receipts'), kind: t('trust.title'), action: () => setTab('receipts') },
  ]), []);

  return (
    <main class="hub view-trust">
      <header class="hub-head">
        <div>
          <h1>{t('trust.title')}</h1>
          <p>{t('trust.sub')}</p>
        </div>
      </header>
      <div class="trust-wrap settle">
        <Tabs label={t('trust.tabs')} value={tab} onChange={setTab} items={[
          { id: 'approvals', label: t('trust.tab.approvals'), panel: <ApprovalsInbox /> },
          { id: 'audit', label: t('trust.tab.audit'), panel: <AuditStory /> },
          { id: 'ledger', label: t('trust.tab.ledger'), panel: <ProvenanceLedger /> },
          { id: 'receipts', label: t('trust.tab.receipts'), panel: <Receipts /> },
        ]} />
      </div>
      <ToastHost />
    </main>
  );
}
