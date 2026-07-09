// Unified four-eyes ApprovalsInbox (revamp B2). ONE place to see every pending
// four-eyes request (org-default set/clear, fleet-wide deploy, freeze) and to
// co-sign or refuse it — replacing the per-view approval fragments.
//
//  - A distinct approver is required, so the requester's own co-sign is disabled
//    (server also enforces it → 403).
//  - Each request surfaces its expires_at (server stamps a default 24h TTL,
//    revamp B1). An expired request shows a disabled "expired" state; a co-sign
//    that races past the deadline gets a 409 mapped to the same message.
import { useEffect, useState } from 'preact/hooks';
import { approveApproval, listApprovals, rejectApproval } from '../api.js';
import { sessionState } from '../session.jsx';
import { LoadError } from '../components/loaderror.jsx';
import { t, fmtDate } from '../i18n.js';
import type { Approval } from '../api.gen.js';

// isExpired reports whether an approval's co-sign deadline has passed. A zero/
// absent expires_at means "no expiry" (migration-safe), so it never expires.
function isExpired(a: Approval): boolean {
  if (!a.expires_at) return false;
  const ms = new Date(a.expires_at).getTime();
  return !isNaN(ms) && ms <= Date.now();
}

export function ApprovalsView() {
  const [items, setItems] = useState<Approval[]>([]);
  const [state, setState] = useState<'loading' | 'ok' | 'forbidden' | 'error'>('loading');
  const [note, setNote] = useState('');

  async function reload() {
    setState((s) => (s === 'ok' ? s : 'loading'));
    try {
      setItems(await listApprovals());
      setState('ok');
    } catch (e) {
      if (String(e).includes('403')) setState('forbidden');
      else setState('error');
    }
  }

  useEffect(() => {
    void reload();
  }, []);

  const mySub = sessionState.value?.sub || '';

  async function act(id: string, action: 'approve' | 'reject') {
    setNote('');
    try {
      const resp = action === 'approve' ? await approveApproval(id) : await rejectApproval(id);
      if (resp.status === 403) setNote(t('approvals.self'));
      else if (resp.status === 409) setNote(t('approvals.expired_note'));
      else if (!resp.ok) setNote(t('approvals.action_failed', { action, status: resp.status }));
      await reload();
    } catch {
      setNote(t('approvals.action_failed_offline', { action }));
    }
  }

  if (state === 'forbidden') {
    return (
      <div class="view-approvals" data-view="approvals">
        <h2>{t('approvals.title')}</h2>
        <p class="warn" data-approvals-forbidden="1">{t('approvals.forbidden')}</p>
      </div>
    );
  }

  const pending = items.filter((a) => a.state === 'pending');

  return (
    <div class="view-approvals" data-view="approvals">
      <h2>
        {t('approvals.heading')} <span class="muted">({pending.length})</span>
      </h2>
      {state === 'loading' && <p class="muted" data-approvals-loading="1">{t('approvals.loading')}</p>}
      {state === 'error' && <LoadError onRetry={reload} />}
      {state === 'ok' && pending.length === 0 && <p class="muted">{t('approvals.empty')}</p>}
      <ul class="approval-list">
        {pending.map((a) => {
          const mine = a.approved_by === mySub;
          const expired = isExpired(a);
          const disabled = mine || expired;
          return (
            <li key={a.id} class="approval-row" data-approval-id={a.id} data-requester={a.approved_by} data-expired={expired ? '1' : '0'}>
              <span class="approval-kind">{a.kind}</span>{' '}
              <span class="muted">
                {t('approvals.target', { target: a.target || '—' })} <b>{a.approved_by}</b>
                {mine ? t('approvals.you') : ''}
              </span>{' '}
              {a.expires_at && (
                <span class={'badge ' + (expired ? 'badge-pending' : '')} data-approval-expires={a.expires_at}>
                  {expired ? t('approvals.expired') : t('approvals.expires', { when: fmtDate(a.expires_at) })}
                </span>
              )}{' '}
              <button
                class="btn btn-primary"
                data-approve-btn={a.id}
                disabled={disabled}
                title={mine ? t('approvals.self') : expired ? t('approvals.expired_note') : t('approvals.approve')}
                onClick={() => void act(a.id, 'approve')}
              >
                {t('approvals.approve')}
              </button>{' '}
              <button
                class="btn btn-quiet"
                data-reject-btn={a.id}
                disabled={expired}
                onClick={() => void act(a.id, 'reject')}
              >
                {t('approvals.reject')}
              </button>
            </li>
          );
        })}
      </ul>
      {note && <p class="warn" data-approvals-note="1">{note}</p>}
    </div>
  );
}
