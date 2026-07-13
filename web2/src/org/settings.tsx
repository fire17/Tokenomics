// Org settings (Org §2.7) — SSO, retention, and org defaults are now BOUND to the
// real route (GET /v1/org/settings); branding remains the multi-tenant theming seam.
//
// Board #20: these three panels used to render i18n LITERALS as if they were the
// tenant's configuration — "https://sso.example.com" as the issuer, "365 days" of
// audit retention, "usage-sharing: opt-in" as the consent posture. Every one of those
// was fiction, and the last is a privacy claim nothing verified. They are gone. The
// panels now show what the server says and nothing else; while the handler is landing
// (501, lane W-ORG) they say exactly that. The pills stay until the registry flips.
//
// FORK-6 is rendered as a TRUTH, not a number: audit retention is not a setting,
// because the audit chain is deliberately unbounded — purging it would break
// entry_hash = H(prev ‖ entry) and invalidate every receipt anchor. A panel that
// showed "365 days" there was promising a policy the system must never implement.
import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { SegmentedControl } from '../ui/kit.js';
import { PanelBody } from '../ui/panelstate.js';
import { apiGetPanel, type PanelState } from '../api.js';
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

interface Tenant { id: string; name: string; accent: string; ink: string; }
// Each ink clears WCAG AA (≥4.5:1) on its accent — verified: #fff on #6a45e8 = 5.79,
// #06131a on #22d3ee = 10.5, #1a1200 on #f5b544 = 10.4.
const TENANTS: Tenant[] = [
  { id: 'default', name: 'Tokenomics', accent: '#6a45e8', ink: '#ffffff' },
  { id: 'rayzone', name: 'Rayzone', accent: '#22d3ee', ink: '#06131a' },
  { id: 'acme', name: 'Acme Corp', accent: '#f5b544', ink: '#1a1200' },
];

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

export function OrgSettings() {
  const [tenant, setTenant] = useState<Tenant>(TENANTS[0]);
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
        <div class="org-tenants">
          <SegmentedControl
            label={t('org.brand.title')}
            value={tenant.id}
            onChange={(id) => setTenant(TENANTS.find((tn) => tn.id === id) ?? TENANTS[0])}
            options={TENANTS.map((tn) => ({ value: tn.id, label: tn.name }))}
          />
        </div>
        <div class="org-brand-preview">
          <span class="org-tenant-swatch" style={{ background: tenant.accent }} aria-hidden="true" />
          <span class="org-brand-chip" style={{ background: tenant.accent, color: tenant.ink }}>{tenant.name}</span>
          <button type="button" class="org-brand-cta" style={{ background: tenant.accent, color: tenant.ink }}>{t('org.brand.sample')}</button>
        </div>
        <p class="og-note">{t('org.brand.seam')}</p>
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
