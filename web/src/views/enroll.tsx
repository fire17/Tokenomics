// Enrollment onboarding surface (VAL-FLEET-017/018). Lists the PENDING
// (unused/unrevoked/unexpired) enrollment tokens with their metadata
// (note/created_by/created_at/expires_at) from GET /v1/enroll/pending, and lets an
// admin revoke any unused token (DELETE /v1/enroll/token/{id}) — the row
// disappears on the 204. A newly-minted token's plaintext is shown ONCE and never
// persisted client-side (VAL-FLEET-016), consistent with the fleet empty-state CTA.
import { useEffect, useState } from 'preact/hooks';
import { getPendingTokens, mintEnrollToken, revokeEnrollToken } from '../api.js';
import { can } from '../session.jsx';
import { t } from '../i18n.js';
import type { EnrollTokenMint } from '../api.gen.js';
import type { PendingToken } from '../detail.types.js';

export function EnrollView() {
  const [pending, setPending] = useState<PendingToken[] | null>(null);
  const [err, setErr] = useState('');
  const [mint, setMint] = useState<EnrollTokenMint | null>(null);
  const [busy, setBusy] = useState('');

  const manage = can('manage_admins');

  async function refresh() {
    try {
      setPending(await getPendingTokens());
    } catch (e) {
      setErr(String(e));
    }
  }

  useEffect(() => {
    if (manage) void refresh();
    else setPending([]);
  }, [manage]);

  async function onRevoke(id: string) {
    setBusy(id);
    try {
      const resp = await revokeEnrollToken(id);
      if (resp.status === 204 || resp.ok) {
        // Remove the row locally on success (matches the server truth on refetch).
        setPending((prev) => (prev ? prev.filter((t) => t.id !== id) : prev));
      } else {
        setErr(t('enroll.revoke_failed', { status: resp.status }));
      }
    } catch (e) {
      setErr(String(e));
    } finally {
      setBusy('');
    }
  }

  async function onMint() {
    setErr('');
    try {
      setMint(await mintEnrollToken('onboarding'));
      await refresh();
    } catch (e) {
      setErr(String(e));
    }
  }

  return (
    <div class="view-enroll" data-view="enroll">
      <h2>{t('enroll.title')}</h2>
      {!manage ? (
        <p class="muted" data-enroll-gated="1">{t('enroll.gated')}</p>
      ) : (
        <>
          <div class="enroll-actions">
            <button class="btn btn-primary" data-action="mint-enroll-token" onClick={() => void onMint()}>
              {t('enroll.mint')}
            </button>
          </div>
          {err && <p class="warn" data-enroll-error>{err}</p>}
          {mint && (
            <div class="enroll-once" data-enroll-once="1">
              <p class="warn">{t('enroll.shown_once')}</p>
              <dl>
                <dt>{t('enroll.token')}</dt>
                <dd>
                  <code data-enroll-token>{mint.token}</code>
                </dd>
                <dt>{t('enroll.install_cmd')}</dt>
                <dd>
                  <code data-enroll-cmd>{mint.install_cmd}</code>
                </dd>
                <dt>{t('enroll.expires')}</dt>
                <dd>{mint.expires_at}</dd>
              </dl>
            </div>
          )}

          <h3>{t('enroll.pending_title')}</h3>
          {pending === null ? (
            <p class="muted">{t('enroll.loading')}</p>
          ) : pending.length === 0 ? (
            <p class="muted" data-pending-empty="1">{t('enroll.none_pending')}</p>
          ) : (
            <table class="pending-table" data-pending-table>
              <thead>
                <tr>
                  <th>{t('enroll.col_note')}</th>
                  <th>{t('enroll.col_created_by')}</th>
                  <th>{t('enroll.col_created')}</th>
                  <th>{t('enroll.col_expires')}</th>
                  <th></th>
                </tr>
              </thead>
              <tbody>
                {pending.map((t) => (
                  <tr key={t.id} data-pending-token={t.id}>
                    <td data-pending-note>{t.note || '—'}</td>
                    <td data-pending-created-by>{t.created_by || '—'}</td>
                    <td data-pending-created-at>{t.created_at}</td>
                    <td data-pending-expires-at>{t.expires_at}</td>
                    <td>
                      <button
                        class="btn btn-quiet btn-danger"
                        data-action="revoke-token"
                        disabled={busy === t.id}
                        onClick={() => void onRevoke(t.id)}
                      >
                        {busy === t.id ? t('enroll.revoking') : t('enroll.revoke')}
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </>
      )}
    </div>
  );
}
