// Org hub (FRONTEND-V2-DESIGN.md §2.7) — admins/roles + the permission matrix
// (LIVE, Owner-gated) and the preview settings cluster (SSO, branding multi-tenant
// seam, retention, defaults). Toasts host here (one hub mounts at a time).
import { useState, useEffect } from 'preact/hooks';
import { Tabs, ToastHost } from '../ui/kit.js';
import { registerCommands } from '../ui/palette.js';
import { t } from '../i18n.js';
import { AdminsRoles } from '../org/admins.js';
import { OrgSettings } from '../org/settings.js';

export default function Org() {
  const [tab, setTab] = useState('admins');
  useEffect(() => registerCommands([
    { id: 'org.admins', label: t('org.tab.admins'), kind: t('org.title'), action: () => setTab('admins') },
    { id: 'org.settings', label: t('org.tab.settings'), kind: t('org.title'), action: () => setTab('settings') },
  ]), []);

  return (
    <main class="hub view-org">
      <header class="hub-head">
        <div>
          <h1>{t('org.title')}</h1>
          <p>{t('org.sub')}</p>
        </div>
      </header>
      <div class="org-wrap settle">
        <Tabs label={t('org.tabs')} value={tab} onChange={setTab} items={[
          { id: 'admins', label: t('org.tab.admins'), panel: <AdminsRoles /> },
          { id: 'settings', label: t('org.tab.settings'), panel: <OrgSettings /> },
        ]} />
      </div>
      <ToastHost />
    </main>
  );
}
