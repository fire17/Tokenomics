// Org settings (Org §2.7) — SSO, branding, retention, and org defaults. All PREVIEW
// (no v2 route serves these yet) so every panel wears a pill and nothing here
// persists. Branding is the MULTI-TENANT THEMING SEAM: each tenant carries an accent
// AND a readable ink (≥4.5:1 on that accent) so the preview chips never fail contrast.
// The tenant picker is the kit SegmentedControl (keyboard-correct radiogroup).
import type { ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import { SegmentedControl } from '../ui/kit.js';
import { PreviewPill } from '../wired.js';
import { t } from '../i18n.js';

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
        <p class="og-note">{t('org.sso.sub')}</p>
        <Field label={t('org.sso.provider')} value={t('org.sso.providerVal')} />
        <Field label={t('org.sso.issuer')} value={t('org.sso.issuerVal')} />
        <Field label={t('org.sso.clientId')} value={t('org.sso.clientIdVal')} />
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
        <Field label={t('org.ret.audit')} value={t('org.ret.auditVal')} />
        <Field label={t('org.ret.messages')} value={t('org.ret.messagesVal')} />
        <Field label={t('org.ret.usage')} value={t('org.ret.usageVal')} />
      </Panel>

      <Panel id="defaults" title={t('org.def.title')}>
        <p class="og-note">{t('org.def.sub')}</p>
        <Field label={t('org.def.role')} value={t('org.def.roleVal')} />
        <Field label={t('org.def.policy')} value={t('org.def.policyVal')} />
        <Field label={t('org.def.consent')} value={t('org.def.consentVal')} />
      </Panel>
    </div>
  );
}
