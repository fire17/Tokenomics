// Enrollment onboarding surface (VAL-FLEET-017/018). Lists the PENDING
// (unused/unrevoked/unexpired) enrollment tokens with their metadata
// (note/created_by/created_at/expires_at) from GET /v1/enroll/pending, and lets an
// admin revoke any unused token (DELETE /v1/enroll/token/{id}) — the row
// disappears on the 204. A newly-minted token's plaintext is shown ONCE and never
// persisted client-side (VAL-FLEET-016), consistent with the fleet empty-state CTA.
import { useEffect, useState } from 'preact/hooks';
import { getPendingTokens, mintEnrollToken, revokeEnrollToken } from '../api.js';
import { can } from '../session.jsx';
import { ConfirmDialog } from '../components/confirmdialog.jsx';
import { t, fmtDate } from '../i18n.js';
import type { EnrollTokenMint } from '../api.gen.js';
import type { PendingToken } from '../detail.types.js';
import { addCatalog } from '../i18n.js';
import { enrollCatalog } from '../i18n/enroll.js';

// This view's strings ride THIS chunk, not the first-paint catalog (board #15).
// Merged at module eval — before any component below renders.
addCatalog(enrollCatalog);

export function EnrollView() {
  const [pending, setPending] = useState<PendingToken[] | null>(null);
  const [err, setErr] = useState('');
  const [mint, setMint] = useState<EnrollTokenMint | null>(null);
  const [busy, setBusy] = useState('');
  const [copied, setCopied] = useState('');
  const [confirmRevoke, setConfirmRevoke] = useState<string | null>(null);

  // Copy the one-time secret to the clipboard with per-field "copied" feedback
  // (A4 R0-4). A blocked clipboard is non-fatal — the value stays selectable.
  async function copy(text: string, which: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(which);
    } catch {
      /* clipboard unavailable; the code block is still selectable manually */
    }
  }

  const manage = can('manage_admins');

  async function refresh() {
    try {
      setPending(await getPendingTokens());
    } catch {
      setErr(t('enroll.load_error'));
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
    } catch {
      setErr(t('enroll.revoke_error'));
    } finally {
      setBusy('');
    }
  }

  async function onMint() {
    setErr('');
    setCopied('');
    try {
      setMint(await mintEnrollToken('onboarding'));
      await refresh();
    } catch {
      setErr(t('enroll.mint_failed'));
    }
  }

  return (
    <div class="view-enroll" data-view="enroll">
      <h2>{t('enroll.title')}</h2>
      {!manage ? (
        <p class="muted" data-enroll-gated="1">{t('enroll.gated')}</p>
      ) : (
        <>
          <p class="enroll-intro">{t('enroll.intro')}</p>
          <div class="enroll-actions">
            <button class="btn btn-primary" data-action="mint-enroll-token" onClick={() => void onMint()}>
              {t('enroll.mint')}
            </button>
          </div>
          {err && <p class="warn" data-enroll-error>{err}</p>}
          {mint && (
            <div class="enroll-once" data-enroll-once="1">
              {/* Persistent "shown once — save it now" callout (A4 R0-4): it
                  stays visible the whole time the secret is on screen. */}
              <p class="warn enroll-callout" data-enroll-callout="1" role="alert">
                <strong>{t('enroll.shown_once')}</strong>
              </p>
              <dl>
                <dt>{t('enroll.token')}</dt>
                <dd>
                  <code data-enroll-token>{mint.token}</code>{' '}
                  <button
                    class="btn btn-quiet"
                    data-action="copy-token"
                    onClick={() => void copy(mint.token, 'token')}
                  >
                    {copied === 'token' ? t('enroll.copied') : t('enroll.copy')}
                  </button>
                </dd>
                <dt>{t('enroll.install_cmd')}</dt>
                <dd>
                  <code data-enroll-cmd>{mint.install_cmd}</code>{' '}
                  <button
                    class="btn btn-quiet"
                    data-action="copy-cmd"
                    onClick={() => void copy(mint.install_cmd, 'cmd')}
                  >
                    {copied === 'cmd' ? t('enroll.copied') : t('enroll.copy')}
                  </button>
                </dd>
                <dt>{t('enroll.expires')}</dt>
                <dd>{fmtDate(mint.expires_at)}</dd>
              </dl>
            </div>
          )}

          <h3>{t('enroll.pending_title')}</h3>
          {pending === null ? (
            <p class="muted">{t('enroll.loading')}</p>
          ) : pending.length === 0 ? (
            <p class="enroll-empty" data-pending-empty="1">{t('enroll.none_pending')}</p>
          ) : (
            <div class="table-scroll">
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
                {pending.map((tok) => (
                  <tr key={tok.id} data-pending-token={tok.id}>
                    <td data-pending-note>{tok.note || '—'}</td>
                    <td data-pending-created-by>{tok.created_by || '—'}</td>
                    <td data-pending-created-at>{fmtDate(tok.created_at)}</td>
                    <td data-pending-expires-at>{fmtDate(tok.expires_at)}</td>
                    <td>
                      <button
                        class="btn btn-quiet btn-danger"
                        data-action="revoke-token"
                        disabled={busy === tok.id}
                        onClick={() => setConfirmRevoke(tok.id)}
                      >
                        {busy === tok.id ? t('enroll.revoking') : t('enroll.revoke')}
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            </div>
          )}
          {confirmRevoke && (
            <ConfirmDialog
              title={t('enroll.revoke_confirm_title')}
              message={t('enroll.revoke_confirm_body')}
              confirmLabel={t('enroll.revoke')}
              danger
              onConfirm={() => {
                const id = confirmRevoke;
                setConfirmRevoke(null);
                void onRevoke(id);
              }}
              onCancel={() => setConfirmRevoke(null)}
            />
          )}
        </>
      )}
    </div>
  );
}
