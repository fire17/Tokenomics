// Audit view (SPA-028): renders the hash-chained audit log — who (actor/role),
// what (action), on what (target), when (at) — cursor-paged via
// GET /v1/audit?cursor. Every governed action is audit-visible (vision §E).
import { useEffect, useState } from 'preact/hooks';
import { getAuditPage, verifyAuditChain } from '../api.js';
import { t } from '../i18n.js';
import type { AuditEntry } from '../api.gen.js';

export function AuditView() {
  const [entries, setEntries] = useState<AuditEntry[]>([]);
  const [nextCursor, setNextCursor] = useState<number | undefined>(undefined);
  const [total, setTotal] = useState(0);
  const [state, setState] = useState<'loading' | 'ok' | 'forbidden' | 'error'>('loading');
  const [verify, setVerify] = useState<string>('');

  async function loadPage(cursor?: number) {
    try {
      const page = await getAuditPage(cursor);
      setEntries((prev) => (cursor ? [...prev, ...page.audit] : page.audit));
      setNextCursor(page.next_cursor);
      setTotal(page.count);
      setState('ok');
    } catch (e) {
      // Defense-in-depth is server-side: a viewer who navigates here directly
      // gets the spine's 403, rendered as a normal state.
      if (String(e).includes('403')) setState('forbidden');
      else setState('error');
    }
  }

  useEffect(() => {
    void loadPage();
  }, []);

  if (state === 'forbidden') {
    return (
      <div class="view-audit">
        <h2>{t('audit.title')}</h2>
        <p class="warn" data-audit-forbidden="1">
          {t('audit.forbidden')}
        </p>
      </div>
    );
  }

  return (
    <div class="view-audit">
      <h2>
        {t('audit.log')} <span class="muted">{t('audit.entries', { total })}</span>
      </h2>
      <button
        class="btn"
        data-audit-verify=""
        onClick={async () => {
          try {
            const v = await verifyAuditChain();
            setVerify(v.ok ? t('audit.chain_intact') : t('audit.chain_broken', { at: v.broken_at }));
          } catch {
            setVerify(t('audit.verify_failed'));
          }
        }}
      >
        {t('audit.verify_chain')}
      </button>
      {verify && <span class="muted"> {verify}</span>}
      {state === 'loading' && <p class="muted">{t('audit.loading')}</p>}
      {state === 'error' && <p class="warn">{t('audit.unavailable')}</p>}
      <table class="audit-table">
        <thead>
          <tr>
            <th>{t('audit.col_seq')}</th>
            <th>{t('audit.col_when')}</th>
            <th>{t('audit.col_actor')}</th>
            <th>{t('audit.col_role')}</th>
            <th>{t('audit.col_action')}</th>
            <th>{t('audit.col_target')}</th>
          </tr>
        </thead>
        <tbody>
          {entries.map((e) => (
            <tr key={e.seq} data-audit-seq={e.seq}>
              <td>{e.seq}</td>
              <td>{new Date(e.at).toLocaleString()}</td>
              <td>{e.actor}</td>
              <td>{e.role}</td>
              <td>{e.action}</td>
              <td>{e.target}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {nextCursor !== undefined && nextCursor > 0 && (
        <button class="btn" data-audit-more="" onClick={() => void loadPage(nextCursor)}>
          {t('audit.load_more')}
        </button>
      )}
    </div>
  );
}
