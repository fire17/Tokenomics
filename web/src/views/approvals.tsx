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
import { t } from '../i18n.js';
import type { Approval } from '../api.gen.js';
import { addCatalog } from '../i18n.js';
import { approvalsCatalog } from '../i18n/approvals.js';

// This view's strings ride THIS chunk, not the first-paint catalog (board #15).
// Merged at module eval — before any component below renders.
addCatalog(approvalsCatalog);

// isExpired reports whether an approval's co-sign deadline has passed. A zero/
// absent expires_at means "no expiry" (migration-safe), so it never expires.
function isExpired(a: Approval): boolean {
  if (!a.expires_at) return false;
  const ms = new Date(a.expires_at).getTime();
  return !isNaN(ms) && ms <= Date.now();
}

// remaining computes the live countdown to a co-sign deadline. Urgency steps
// warm as the window closes so a four-eyes request about to lapse is legible at
// a glance (the color pairs with the label, never carries the meaning alone).
type Urgency = 'normal' | 'soon' | 'imminent' | 'expired';
function remaining(expiresAt: string, now: number): { label: string; urgency: Urgency } {
  const ms = new Date(expiresAt).getTime() - now;
  if (isNaN(ms) || ms <= 0) return { label: t('approvals.expired'), urgency: 'expired' };
  const h = Math.floor(ms / 3_600_000);
  const m = Math.floor((ms % 3_600_000) / 60_000);
  const s = Math.floor((ms % 60_000) / 1000);
  if (ms >= 3_600_000) return { label: t('approvals.expires_in', { when: `${h}h ${m}m` }), urgency: 'normal' };
  if (ms >= 300_000) return { label: t('approvals.expires_in', { when: `${m}m` }), urgency: 'soon' };
  return { label: t('approvals.expires_in', { when: m > 0 ? `${m}m ${s}s` : `${s}s` }), urgency: 'imminent' };
}

export function ApprovalsView() {
  const [items, setItems] = useState<Approval[]>([]);
  const [state, setState] = useState<'loading' | 'ok' | 'forbidden' | 'error'>('loading');
  const [note, setNote] = useState('');
  // Live clock for the expiry countdowns — ticks once a second only while there
  // is at least one unexpired deadline on screen (no idle churn).
  const [now, setNow] = useState(() => Date.now());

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

  const hasLiveExpiry = items.some((a) => a.state === 'pending' && a.expires_at && !isExpired(a));
  useEffect(() => {
    if (!hasLiveExpiry) return;
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, [hasLiveExpiry]);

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
      {state === 'ok' && pending.length === 0 && (
        <div class="empty-state" data-approvals-empty="1">
          <p class="empty-state-title">{t('approvals.empty')}</p>
          <p class="empty-state-hint">{t('approvals.empty_hint')}</p>
        </div>
      )}
      <ul class="approval-list">
        {pending.map((a) => {
          const mine = a.approved_by === mySub;
          const expired = isExpired(a);
          const disabled = mine || expired;
          const exp = a.expires_at ? remaining(a.expires_at, now) : null;
          return (
            <li key={a.id} class="approval-row accent-rail" data-approval-id={a.id} data-requester={a.approved_by} data-expired={expired ? '1' : '0'}>
              <div class="approval-main">
                <div class="approval-head">
                  <span class="approval-kind">{a.kind}</span>
                  <span class="four-pill-b">{t('approvals.four_eyes')}</span>
                  {exp && (
                    <span class="approval-expiry" data-urgency={exp.urgency} data-approval-expires={a.expires_at}>
                      {exp.label}
                    </span>
                  )}
                </div>
                <div class="approval-meta">
                  {t('approvals.target', { target: a.target || '—' })} <b class="approval-who">{a.approved_by}</b>
                  {mine ? t('approvals.you') : ''}
                </div>
                {mine && <span class="approval-selfnote">{t('approvals.needs_other')}</span>}
              </div>
              <div class="approval-acts">
                <button
                  class="btn btn-primary"
                  data-approve-btn={a.id}
                  disabled={disabled}
                  title={mine ? t('approvals.self') : expired ? t('approvals.expired_note') : t('approvals.approve')}
                  onClick={() => void act(a.id, 'approve')}
                >
                  {t('approvals.approve')}
                </button>
                <button
                  class="btn btn-quiet"
                  data-reject-btn={a.id}
                  disabled={expired}
                  onClick={() => void act(a.id, 'reject')}
                >
                  {t('approvals.reject')}
                </button>
              </div>
            </li>
          );
        })}
      </ul>
      {note && <p class="warn" data-approvals-note="1" role="status" aria-live="polite">{note}</p>}
    </div>
  );
}
