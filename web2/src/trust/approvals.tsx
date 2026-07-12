// Approvals inbox (Trust §2.6.1) — LIVE four-eyes queue. Pending items show a live
// expiry countdown; the payload opens in a Drawer; approve/reject go through the
// CSRF-guarded mutation (self-cosign disabled — a distinct approver is required,
// VAL-RBAC-003). Resolved items render as read-only history. A 403 is surfaced
// honestly as "you lack the approver capability", never a false-empty.
import { useState, useEffect } from 'preact/hooks';
import { Drawer, EmptyState, pushToast } from '../ui/kit.js';
import { PreviewPill } from '../wired.js';
import { t, fmtDate } from '../i18n.js';
import { getMe } from '../api.js';
import { fetchApprovals, approve, reject, type Approval, type ApprovalsState } from './live.js';

/** Live mm:ss countdown to an ISO deadline; announces "expired" past it. */
function Countdown({ to }: { to: string }) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, []);
  const ms = Date.parse(to) - now;
  if (ms <= 0) return <span class="trust-expiry is-expired">{t('trust.appr.expired')}</span>;
  const s = Math.floor(ms / 1000);
  const label = s >= 3600 ? `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m` : `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
  return <span class={`trust-expiry readout ${ms < 60_000 ? 'is-soon' : ''}`} role="timer">{t('trust.appr.expiresIn', { t: label })}</span>;
}

export function ApprovalsInbox() {
  const [mySub, setMySub] = useState<string | null>(null);
  const [state, setState] = useState<ApprovalsState>({ kind: 'loading' });
  const [nonce, setNonce] = useState(0);
  const [detail, setDetail] = useState<Approval | null>(null);
  const [busy, setBusy] = useState<string | null>(null);

  useEffect(() => { getMe().then((m) => setMySub(m.sub)).catch(() => {}); }, []);
  useEffect(() => {
    const ac = new AbortController();
    setState({ kind: 'loading' });
    fetchApprovals(ac.signal).then(setState).catch(() => {});
    return () => ac.abort();
  }, [nonce]);

  async function act(a: Approval, action: 'approve' | 'reject') {
    setBusy(a.id);
    try {
      await (action === 'approve' ? approve(a.id) : reject(a.id));
      pushToast({ title: t(action === 'approve' ? 'trust.appr.approved' : 'trust.appr.rejected', { kind: a.kind }), tone: 'success' });
      setDetail(null);
      setNonce((n) => n + 1);
    } catch (e) {
      pushToast({ title: t('trust.appr.actionFailed'), body: String((e as Error).message), tone: 'error' });
    } finally {
      setBusy(null);
    }
  }

  const body = () => {
    if (state.kind === 'loading') return <p class="trust-muted" role="status">{t('trust.appr.loading')}</p>;
    if (state.kind === 'error') {
      const msg = state.status === 403 ? t('trust.appr.forbidden') : state.status === 401 ? t('trust.signin') : t('trust.appr.error');
      return (
        <EmptyState icon="⚠" title={msg} live
          action={state.status !== 403 ? <button type="button" class="kit-btn-ghost" onClick={() => setNonce((n) => n + 1)}>{t('trust.retry')}</button> : undefined} />
      );
    }
    const pending = state.items.filter((a) => a.state === 'pending');
    const resolved = state.items.filter((a) => a.state !== 'pending');
    if (pending.length === 0 && resolved.length === 0) {
      return <EmptyState icon="✓" tone="positive" title={t('trust.appr.empty')} body={t('trust.appr.emptyBody')} live />;
    }
    return (
      <>
        <ul class="trust-appr-list">
          {pending.map((a) => {
            const mine = a.approved_by === mySub;
            const expired = !!a.expires_at && Date.parse(a.expires_at) <= Date.now();
            return (
              <li key={a.id} class="trust-appr">
                <div class="trust-appr-main">
                  <span class="trust-appr-kind">{a.kind}</span>
                  <span class="trust-appr-target mono">{a.target || '—'}</span>
                  <span class="trust-appr-who">{t('trust.appr.by', { who: a.approved_by })}</span>
                </div>
                <div class="trust-appr-meta">
                  {a.expires_at ? <Countdown to={a.expires_at} /> : <span class="trust-muted">{t('trust.appr.noExpiry')}</span>}
                  <button type="button" class="kit-btn-ghost" onClick={() => setDetail(a)}>{t('trust.appr.detail')}</button>
                  <button type="button" class="trust-btn-ok" disabled={mine || expired || busy === a.id}
                    title={mine ? t('trust.appr.self') : expired ? t('trust.appr.expiredNote') : undefined}
                    onClick={() => act(a, 'approve')}>{t('trust.appr.approve')}</button>
                  <button type="button" class="trust-btn-bad" disabled={busy === a.id} onClick={() => act(a, 'reject')}>{t('trust.appr.reject')}</button>
                </div>
                {mine ? <p class="trust-appr-selfnote">{t('trust.appr.selfNote')}</p> : null}
              </li>
            );
          })}
        </ul>
        {resolved.length ? (
          <details class="trust-appr-history">
            <summary>{t('trust.appr.history', { n: resolved.length })}</summary>
            <ul class="trust-appr-list is-resolved">
              {resolved.map((a) => (
                <li key={a.id} class={`trust-appr state-${a.state}`}>
                  <div class="trust-appr-main">
                    <span class="trust-appr-kind">{a.kind}</span>
                    <span class="trust-appr-target mono">{a.target || '—'}</span>
                    <span class={`trust-appr-state st-${a.state}`}>{t(`trust.appr.st.${a.state}`)}</span>
                  </div>
                  <span class="trust-muted">{a.approved2_by ? t('trust.appr.cosigned', { who: a.approved2_by }) : fmtDate(a.created_at)}</span>
                </li>
              ))}
            </ul>
          </details>
        ) : null}
        <p class="trust-note">{t('trust.appr.cancelPreview')} <PreviewPill surface="trust.approvals.cancel" /></p>
      </>
    );
  };

  return (
    <section class="panel trust-approvals" aria-labelledby="trust-appr-h">
      <div class="panel-head">
        <h2 id="trust-appr-h">{t('trust.appr.title')}</h2>
      </div>
      {body()}
      <Drawer open={!!detail} onClose={() => setDetail(null)} title={t('trust.appr.payloadTitle')}
        footer={detail && detail.state === 'pending' ? (
          <>
            <button type="button" class="trust-btn-bad" disabled={busy === detail.id} onClick={() => act(detail, 'reject')}>{t('trust.appr.reject')}</button>
            <button type="button" class="trust-btn-ok" disabled={detail.approved_by === mySub || busy === detail.id} onClick={() => act(detail, 'approve')}>{t('trust.appr.approve')}</button>
          </>
        ) : undefined}>
        {detail ? (
          <dl class="trust-payload">
            <div><dt>{t('trust.appr.fKind')}</dt><dd>{detail.kind}</dd></div>
            <div><dt>{t('trust.appr.fTarget')}</dt><dd class="mono">{detail.target || '—'}</dd></div>
            <div><dt>{t('trust.appr.fRequester')}</dt><dd class="mono">{detail.approved_by}</dd></div>
            {detail.expires_at ? <div><dt>{t('trust.appr.fExpiry')}</dt><dd><Countdown to={detail.expires_at} /></dd></div> : null}
            {Object.entries(detail.payload ?? {}).map(([k, v]) => (
              <div key={k}><dt class="mono">{k}</dt><dd class="mono">{v}</dd></div>
            ))}
          </dl>
        ) : null}
      </Drawer>
    </section>
  );
}
