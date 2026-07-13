// Audit view (SPA-028): renders the hash-chained audit log — who (actor/role),
// what (action), on what (target), when (at) — cursor-paged via
// GET /v1/audit?cursor. Every governed action is audit-visible (vision §E).
import { useEffect, useState } from 'preact/hooks';
import { getAuditPage, verifyAuditChain } from '../api.js';
import { LoadError } from '../components/loaderror.jsx';
import { t, fmtDate } from '../i18n.js';
import type { AuditEntry } from '../api.gen.js';
import { addCatalog } from '../i18n.js';
import { auditCatalog } from '../i18n/audit.js';

// This view's strings ride THIS chunk, not the first-paint catalog (board #15).
// Merged at module eval — before any component below renders.
addCatalog(auditCatalog);

export function AuditView() {
  const [entries, setEntries] = useState<AuditEntry[]>([]);
  const [nextCursor, setNextCursor] = useState<number | undefined>(undefined);
  const [total, setTotal] = useState(0);
  const [state, setState] = useState<'loading' | 'ok' | 'forbidden' | 'error'>('loading');
  const [verify, setVerify] = useState<{ text: string; ok: boolean } | null>(null);
  // Client-side filter over the LOADED pages (actor/action substring + date
  // range). Load more to bring more rows into the filterable window.
  const [fActor, setFActor] = useState('');
  const [fAction, setFAction] = useState('');
  const [fFrom, setFFrom] = useState('');
  const [fTo, setFTo] = useState('');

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

  const filtered = entries.filter((e) => {
    if (fActor && !e.actor.toLowerCase().includes(fActor.toLowerCase())) return false;
    if (fAction && !e.action.toLowerCase().includes(fAction.toLowerCase())) return false;
    if (fFrom || fTo) {
      const ts = new Date(e.at).getTime();
      if (fFrom && ts < new Date(fFrom).getTime()) return false;
      if (fTo && ts > new Date(fTo).getTime() + 86400000) return false; // inclusive end-of-day
    }
    return true;
  });

  // Export the CURRENT filtered view as a JSON download (no network round-trip,
  // no dependency — Blob + object URL).
  function exportJSON() {
    const blob = new Blob([JSON.stringify(filtered, null, 2)], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = 'audit-export.json';
    a.click();
    URL.revokeObjectURL(url);
  }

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
      <div class="audit-toolbar">
        <button
          class="btn"
          data-audit-verify=""
          onClick={async () => {
            try {
              const v = await verifyAuditChain();
              setVerify({
                text: v.ok ? t('audit.chain_intact') : t('audit.chain_broken', { at: v.broken_at }),
                ok: v.ok,
              });
            } catch {
              setVerify({ text: t('audit.verify_failed'), ok: false });
            }
          }}
        >
          {t('audit.verify_chain')}
        </button>
        {verify && (
          <span
            class={'chain-status ' + (verify.ok ? 'chain-status-ok' : 'chain-status-bad')}
            role="status"
            aria-live="polite"
            data-audit-verify-ok={verify.ok ? '1' : '0'}
          >
            {verify.text}
          </span>
        )}
        {entries.length > 0 && (
          <div class="audit-filters" data-audit-filters="1">
            <input
              class="audit-filter"
              data-audit-filter="actor"
              type="text"
              placeholder={t('audit.filter_actor')}
              aria-label={t('audit.filter_actor')}
              value={fActor}
              onInput={(e) => setFActor((e.target as HTMLInputElement).value)}
            />
            <input
              class="audit-filter"
              data-audit-filter="action"
              type="text"
              placeholder={t('audit.filter_action')}
              aria-label={t('audit.filter_action')}
              value={fAction}
              onInput={(e) => setFAction((e.target as HTMLInputElement).value)}
            />
            <input
              class="audit-filter"
              data-audit-filter="from"
              type="date"
              aria-label={t('audit.filter_from')}
              value={fFrom}
              onInput={(e) => setFFrom((e.target as HTMLInputElement).value)}
            />
            <input
              class="audit-filter"
              data-audit-filter="to"
              type="date"
              aria-label={t('audit.filter_to')}
              value={fTo}
              onInput={(e) => setFTo((e.target as HTMLInputElement).value)}
            />
            <button class="btn btn-quiet" data-audit-export="" disabled={filtered.length === 0} onClick={exportJSON}>
              {t('audit.export', { count: filtered.length })}
            </button>
          </div>
        )}
      </div>
      {state === 'loading' && (
        <p class="muted" role="status" aria-live="polite">
          {t('audit.loading')}
        </p>
      )}
      {state === 'error' && <LoadError onRetry={() => void loadPage()} />}
      {/* Genuinely-empty log (never any entries) teaches the surface instead of
          leaving a lone header row over dead space. Distinct from a filtered-to-
          empty result, which keeps the table + a "clear filters" hint. */}
      {state === 'ok' && entries.length === 0 && (
        <div class="empty-state" data-audit-empty="1">
          <p class="empty-state-title">{t('audit.empty')}</p>
          <p class="empty-state-hint">{t('audit.empty_hint')}</p>
        </div>
      )}
      {state === 'ok' && entries.length > 0 && (
        <>
          {filtered.length === 0 && (
            <p class="muted" data-audit-nomatch="1" role="status" aria-live="polite">
              {t('audit.no_match')}
            </p>
          )}
          <div class="table-scroll">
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
                {filtered.map((e) => (
                  <tr key={e.seq} data-audit-seq={e.seq}>
                    <td>{e.seq}</td>
                    <td>{fmtDate(e.at)}</td>
                    <td>{e.actor}</td>
                    <td>{e.role}</td>
                    <td>{e.action}</td>
                    <td>{e.target}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {nextCursor !== undefined && nextCursor > 0 && (
            <button class="btn" data-audit-more="" onClick={() => void loadPage(nextCursor)}>
              {t('audit.load_more')}
            </button>
          )}
        </>
      )}
    </div>
  );
}
