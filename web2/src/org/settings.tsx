// Org settings (Org §2.7). ALL FOUR panels — SSO, branding, retention, defaults — are
// now bound to the real route (GET/PUT /v1/org/settings, handler landed).
//
// Board #20 killed the read-side fiction: these panels used to render i18n LITERALS as
// if they were the tenant's configuration — "https://sso.example.com" as the issuer,
// "365 days" of audit retention, "usage-sharing: opt-in" as the consent posture. Every
// one was invented, and the last is a privacy claim nothing verified.
//
// This pass kills the last one, on the WRITE side: branding used to switch between a
// hardcoded roster of invented tenant brands that existed nowhere but this file. It
// looked like a live multi-tenant control — pick a tenant, watch the chip change —
// while the server's actual branding never moved. It now edits the one real branding
// record and PUTs it. (The guard in cmd/tokenomicsd/w2v2_guard_test.go asserts those
// invented names never come back, which is why they are not repeated here.)
//
// FORK-6 is rendered as a TRUTH, not a number: audit retention is not a setting,
// because the audit chain is deliberately unbounded — purging it would break
// entry_hash = H(prev ‖ entry) and invalidate every receipt anchor. A panel that
// showed "365 days" there was promising a policy the system must never implement.
import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { PanelBody } from '../ui/panelstate.js';
import { apiGetPanel, apiMutate, type PanelState } from '../api.js';
import { PreviewPill } from '../wired.js';
import { t } from '../i18n.js';

// The wire shape of GET /v1/org/settings (mirrors store.OrgSettings). audit_days is
// deliberately ABSENT from the server type (FORK-6) — so it is absent here too.
interface OrgSettingsDTO {
  sso?: { provider?: string; issuer?: string; client_id?: string };
  branding?: { id?: string; name?: string; accent?: string; ink?: string };
  retention?: { usage_days?: number; messages_days?: number };
  defaults?: { default_role?: string; default_policy?: string; default_team?: string; usage_sharing?: boolean };
  updated_by?: string;
  updated_at?: string;
}

const ORG_SETTINGS_ROUTE = 'GET /v1/org/settings';

interface Branding { id?: string; name?: string; accent?: string; ink?: string; }

// There is exactly ONE branding record (store.OrgSettings is a singleton), it is served
// by GET /v1/org/settings, and it is written by PUT. The panel edits THAT and nothing
// else — no local roster, no client-side tenant list.
//
// Contrast is the server's rule, not a suggestion: putBrandingDirect rejects an
// accent/ink pair below WCAG AA 4.5:1 (VAL-ORG-002) — an unreadable chip never ships.
// We surface that refusal verbatim rather than pre-empting it with our own math: two
// contrast implementations would be two answers, and the server's is the one that
// decides.
const BRAND_FALLBACK_INK = '#ffffff';

function Panel({ id, title, children }: { id: string; title: string; children: ComponentChildren }) {
  return (
    <section class="panel org-set" aria-labelledby={`org-set-${id}`}>
      <div class="panel-head">
        <h3 id={`org-set-${id}`}>{title}</h3>
        <PreviewPill surface={`org.${id}`} />
      </div>
      {children}
    </section>
  );
}

/** A read-only field over a REAL server value. An absent value renders as "—", never
 *  as a plausible-looking default: the panel must not fill a gap with fiction. */
function Field({ label, value }: { label: string; value?: string | number | null }) {
  const shown = value === undefined || value === null || value === '' ? t('org.unset') : String(value);
  return (
    <label class="org-field">
      <span class="org-field-label">{label}</span>
      <input class="kit-input" value={shown} readOnly aria-readonly="true" />
    </label>
  );
}

/** BrandingEditor edits the org's ONE branding record and PUTs it. Everything it shows
 *  comes from the server; the preview chip is a preview of what WOULD be saved, which is
 *  why it is drawn from the draft rather than from the persisted value. */
function BrandingEditor({ current, onSaved }: { current: Branding; onSaved: () => void }) {
  const [name, setName] = useState(current.name ?? '');
  const [accent, setAccent] = useState(current.accent ?? '');
  const [ink, setInk] = useState(current.ink ?? '');
  const [busy, setBusy] = useState(false);
  // failure holds the SERVER's refusal (e.g. "branding_low_contrast: 2.10:1, below the
  // 4.5:1 floor"). Showing it verbatim tells the operator what to change; a generic
  // "save failed" would make them guess at a rule the server already stated exactly.
  const [failure, setFailure] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);

  const dirty = name !== (current.name ?? '') || accent !== (current.accent ?? '') || ink !== (current.ink ?? '');

  const save = async () => {
    setBusy(true);
    setFailure(null);
    setSaved(false);
    try {
      await apiMutate('PUT', '/v1/org/settings', { branding: { id: current.id, name, accent, ink } });
      setSaved(true);
      onSaved(); // re-read: the panel shows what PERSISTED, never what we hoped would persist
    } catch (e) {
      setFailure(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  // The chip previews the DRAFT. If its contrast is below the floor the server will
  // refuse the save — we do not hide the preview, because seeing the unreadable pair is
  // the fastest way to understand the refusal.
  const chipInk = ink || BRAND_FALLBACK_INK;

  return (
    <div class="org-brand-editor">
      <label class="org-field">
        <span class="org-field-label">{t('org.brand.name')}</span>
        <input class="kit-input" value={name} onInput={(e) => setName((e.target as HTMLInputElement).value)} />
      </label>
      <label class="org-field">
        <span class="org-field-label">{t('org.brand.accent')}</span>
        <input class="kit-input" value={accent} placeholder="#6a45e8"
               onInput={(e) => setAccent((e.target as HTMLInputElement).value)} />
      </label>
      <label class="org-field">
        <span class="org-field-label">{t('org.brand.ink')}</span>
        <input class="kit-input" value={ink} placeholder="#ffffff"
               onInput={(e) => setInk((e.target as HTMLInputElement).value)} />
      </label>

      <div class="org-brand-preview">
        <span class="org-tenant-swatch" style={{ background: accent }} aria-hidden="true" />
        <span class="org-brand-chip" style={{ background: accent, color: chipInk }}>{name || t('org.unset')}</span>
      </div>

      <div class="org-brand-actions">
        <button type="button" class="kit-btn" disabled={!dirty || busy} onClick={save}>
          {busy ? t('org.brand.saving') : t('org.brand.save')}
        </button>
        {saved && !dirty && <span class="og-note" role="status">{t('org.brand.saved')}</span>}
      </div>

      {failure && (
        <p class="org-brand-error" role="alert">{t('org.brand.refused')} {failure}</p>
      )}
      <p class="og-note">{t('org.brand.contrastRule')}</p>
    </div>
  );
}

export function OrgSettings() {
  const [state, setState] = useState<PanelState<OrgSettingsDTO>>({ kind: 'loading' });
  const [nonce, setNonce] = useState(0);

  useEffect(() => {
    const ac = new AbortController();
    setState({ kind: 'loading' });
    apiGetPanel<OrgSettingsDTO>('/v1/org/settings', ac.signal).then((st) => setState(st)).catch(() => {});
    return () => ac.abort();
  }, [nonce]);

  const retry = () => setNonce((n) => n + 1);

  return (
    <div class="org-settings-grid">
      <Panel id="sso" title={t('org.sso.title')}>
        <p class="og-note">{t('org.sso.sub')}</p>
        <PanelBody state={state} route={ORG_SETTINGS_ROUTE} onRetry={retry}>
          {(s) => (
            <>
              <Field label={t('org.sso.provider')} value={s.sso?.provider} />
              <Field label={t('org.sso.issuer')} value={s.sso?.issuer} />
              <Field label={t('org.sso.clientId')} value={s.sso?.client_id} />
              {/* FORK-7: there is no client-secret field on the wire, and there is none
                  here. A secret must never round-trip through a browser. */}
              <p class="og-note">{t('org.sso.noSecret')}</p>
            </>
          )}
        </PanelBody>
      </Panel>

      <Panel id="branding" title={t('org.brand.title')}>
        <p class="og-note">{t('org.brand.sub')}</p>
        <PanelBody state={state} route={ORG_SETTINGS_ROUTE} onRetry={retry}>
          {(s) => <BrandingEditor current={s.branding ?? {}} onSaved={retry} />}
        </PanelBody>
      </Panel>

      <Panel id="retention" title={t('org.ret.title')}>
        <p class="og-note">{t('org.ret.sub')}</p>
        <PanelBody state={state} route={ORG_SETTINGS_ROUTE} onRetry={retry}>
          {(s) => (
            <>
              <Field label={t('org.ret.usage')} value={s.retention?.usage_days ? t('org.ret.days', { n: s.retention.usage_days }) : undefined} />
              <Field label={t('org.ret.messages')} value={s.retention?.messages_days ? t('org.ret.days', { n: s.retention.messages_days }) : undefined} />
            </>
          )}
        </PanelBody>
        {/* OUTSIDE the fetch branch on purpose. FORK-6 is not server data — it is a
            standing property of the system: the audit chain is UNBOUNDED BY DESIGN.
            The panel used to promise "365 days" here, a policy that must never be
            implemented (purging the chain breaks entry_hash = H(prev ‖ entry) and
            invalidates every receipt anchor). That truth holds whether or not the
            handler has landed, so it renders in every state. */}
        <p class="org-audit-note" role="note">
          <b>{t('org.ret.auditUnbounded')}</b> {t('org.ret.auditWhy')}
        </p>
      </Panel>

      <Panel id="defaults" title={t('org.def.title')}>
        <p class="og-note">{t('org.def.sub')}</p>
        <PanelBody state={state} route={ORG_SETTINGS_ROUTE} onRetry={retry}>
          {(s) => (
            <>
              <Field label={t('org.def.role')} value={s.defaults?.default_role} />
              <Field label={t('org.def.policy')} value={s.defaults?.default_policy} />
              <Field label={t('org.def.team')} value={s.defaults?.default_team} />
              {/* The consent posture is a PRIVACY assertion. It renders only from the
                  server's boolean — never from a hardcoded "opt-in" claim. */}
              <Field
                label={t('org.def.consent')}
                value={s.defaults?.usage_sharing === undefined
                  ? undefined
                  : t(s.defaults.usage_sharing ? 'org.def.consentOn' : 'org.def.consentOff')}
              />
            </>
          )}
        </PanelBody>
      </Panel>
    </div>
  );
}
