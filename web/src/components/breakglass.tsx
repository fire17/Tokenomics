// Break-glass emergency access (revamp B2 free-win; wires POST /v1/auth/break-glass,
// previously zero-UI). When SSO is unavailable an operator consumes a single-use
// emergency credential to mint an emergency admin session. It is collapsed behind a
// disclosure so it never competes with normal SSO sign-in, and is loud by design
// (the server audits every attempt). On success the new session cookie is set
// server-side and we re-read /v1/me to load the emergency principal.
import { useState } from 'preact/hooks';
import { breakGlass } from '../api.js';
import { initSession } from '../session.jsx';
import { ConfirmDialog } from './confirmdialog.jsx';
import { t } from '../i18n.js';

export function BreakGlassPanel() {
  const [open, setOpen] = useState(false);
  const [cred, setCred] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const [confirm, setConfirm] = useState(false);

  async function submit() {
    if (cred.trim() === '' || busy) return;
    setBusy(true);
    setErr('');
    try {
      const resp = await breakGlass(cred.trim());
      if (resp.ok) {
        setCred('');
        await initSession(); // load the emergency session from the new cookie
        return;
      }
      if (resp.status === 403) setErr(t('breakglass.used'));
      else if (resp.status === 401) setErr(t('breakglass.failed'));
      else if (resp.status === 503) setErr(t('breakglass.unconfigured'));
      else setErr(t('breakglass.error', { status: resp.status }));
    } catch {
      setErr(t('breakglass.offline'));
    } finally {
      setBusy(false);
    }
  }

  if (!open) {
    return (
      <button class="btn btn-quiet break-glass-toggle" data-action="break-glass-open" onClick={() => setOpen(true)}>
        {t('breakglass.open')}
      </button>
    );
  }

  return (
    <div class="break-glass" data-break-glass="1">
      <p class="muted">{t('breakglass.help')}</p>
      <input
        type="password"
        class="break-glass-input"
        data-break-glass-input
        autocomplete="off"
        placeholder={t('breakglass.placeholder')}
        value={cred}
        disabled={busy}
        onInput={(e) => setCred((e.target as HTMLInputElement).value)}
        onKeyDown={(e) => {
          // Enter arms the SAME ConfirmDialog as the submit button — every
          // invocation path is confirm-gated (VAL-SPA-FREEWINS-001).
          if (e.key === 'Enter' && cred.trim() !== '' && !busy) setConfirm(true);
        }}
      />
      <div class="break-glass-actions">
        <button
          class="btn btn-quiet"
          data-action="break-glass-cancel"
          onClick={() => {
            setOpen(false);
            setErr('');
          }}
        >
          {t('common.cancel')}
        </button>
        <button
          class="btn btn-danger"
          data-action="break-glass-submit"
          disabled={busy || cred.trim() === ''}
          onClick={() => setConfirm(true)}
        >
          {busy ? t('breakglass.submitting') : t('breakglass.submit')}
        </button>
      </div>
      {err && <p class="warn" data-break-glass-error="1">{err}</p>}
      {confirm && (
        <ConfirmDialog
          title={t('breakglass.confirm-title')}
          message={t('breakglass.confirm-body')}
          confirmLabel={t('breakglass.submit')}
          danger
          onConfirm={() => {
            setConfirm(false);
            void submit();
          }}
          onCancel={() => setConfirm(false)}
        />
      )}
    </div>
  );
}
