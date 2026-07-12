// Org settings (Org §2.7) — SSO, branding, retention, and org defaults. All PREVIEW
// (no v2 route serves these yet) so every panel wears a pill and nothing here
// persists. Branding is deliberately built as the MULTI-TENANT THEMING SEAM: a
// tenant carries an accent + name that a later wave will drive into the design
// tokens (Rayzone + others). Selecting a tenant previews its accent live — harmless,
// local, and honest.
import type { ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import { PreviewPill } from '../wired.js';
import { t } from '../i18n.js';

interface Tenant { id: string; name: string; accent: string; }
const TENANTS: Tenant[] = [
  { id: 'default', name: 'Tokenomics', accent: '#7c5cff' },
  { id: 'rayzone', name: 'Rayzone', accent: '#22d3ee' },
  { id: 'acme', name: 'Acme Corp', accent: '#f5b544' },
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

function Field({ label, value }: { label: string; value: string }) {
  return (
    <label class="org-field">
      <span class="org-field-label">{label}</span>
      <input class="kit-input" value={value} readOnly aria-readonly="true" />
    </label>
  );
}

export function OrgSettings() {
  const [tenant, setTenant] = useState<Tenant>(TENANTS[0]);
  return (
    <div class="org-settings-grid">
      <Panel id="sso" title={t('org.sso.title')}>
        <p class="trust-note">{t('org.sso.sub')}</p>
        <Field label={t('org.sso.provider')} value="OIDC (Auth-Code + PKCE)" />
        <Field label={t('org.sso.issuer')} value="https://sso.example.com" />
        <Field label={t('org.sso.clientId')} value="tokenomics-console" />
      </Panel>

      <Panel id="branding" title={t('org.brand.title')}>
        <p class="trust-note">{t('org.brand.sub')}</p>
        <div class="org-tenants" role="radiogroup" aria-label={t('org.brand.title')}>
          {TENANTS.map((tn) => (
            <button key={tn.id} type="button" role="radio" aria-checked={tenant.id === tn.id}
              class={`org-tenant ${tenant.id === tn.id ? 'is-active' : ''}`} onClick={() => setTenant(tn)}>
              <span class="org-tenant-swatch" style={{ background: tn.accent }} aria-hidden="true" />
              <span class="org-tenant-name">{tn.name}</span>
            </button>
          ))}
        </div>
        <div class="org-brand-preview">
          <span class="org-brand-chip" style={{ background: tenant.accent }}>{tenant.name}</span>
          <button type="button" class="org-brand-cta" style={{ background: tenant.accent }}>{t('org.brand.sample')}</button>
        </div>
        <p class="trust-note">{t('org.brand.seam')}</p>
      </Panel>

      <Panel id="retention" title={t('org.ret.title')}>
        <p class="trust-note">{t('org.ret.sub')}</p>
        <Field label={t('org.ret.audit')} value="365 days" />
        <Field label={t('org.ret.messages')} value="90 days" />
        <Field label={t('org.ret.usage')} value="180 days" />
      </Panel>

      <Panel id="defaults" title={t('org.def.title')}>
        <p class="trust-note">{t('org.def.sub')}</p>
        <Field label={t('org.def.role')} value="Viewer" />
        <Field label={t('org.def.policy')} value="org-default (four-eyes to change)" />
        <Field label={t('org.def.consent')} value="usage-sharing: opt-in" />
      </Panel>
    </div>
  );
}
