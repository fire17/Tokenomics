// Admins & Roles (Org §2.7) — the LIVE admin roster with inline role changes and a
// team-scope editor (both CSRF-guarded, Owner-only). Below it, the permission
// matrix: the fixed role→capability policy, rendered from the mirror so anyone can
// read what a role can do even without the manage_admins capability. A 403 on the
// roster is honest; the matrix still renders.
import { useState, useEffect } from 'preact/hooks';
import { Table, type Column, Combobox, Drawer, EmptyState, pushToast } from '../ui/kit.js';
import { t, fmtDate } from '../i18n.js';
import { getMe, can, type Me } from '../api.js';
import { fetchAdmins, setAdminRole, setAdminTeams, type Admin, type AdminsState } from './live.js';
import { ROLES, CAPS, roleHasCap } from './roles.js';

export function AdminsRoles() {
  const [me, setMe] = useState<Me | null>(null);
  const [state, setState] = useState<AdminsState>({ kind: 'loading' });
  const [nonce, setNonce] = useState(0);
  const [busy, setBusy] = useState<string | null>(null);
  const [teamsFor, setTeamsFor] = useState<Admin | null>(null);

  useEffect(() => { getMe().then(setMe).catch(() => {}); }, []);
  useEffect(() => {
    const ac = new AbortController();
    setState({ kind: 'loading' });
    fetchAdmins(ac.signal).then(setState).catch(() => {});
    return () => ac.abort();
  }, [nonce]);

  const canManage = can(me, 'manage_admins');

  async function changeRole(sub: string, role: string) {
    setBusy(sub);
    try {
      await setAdminRole(sub, role);
      pushToast({ title: t('org.admins.roleSet', { sub, role }), tone: 'success' });
      setNonce((n) => n + 1);
    } catch (e) {
      pushToast({ title: t('org.admins.roleFail'), body: String((e as Error).message), tone: 'error' });
    } finally { setBusy(null); }
  }
  async function saveTeams(sub: string, teams: string[]) {
    setBusy(sub);
    try {
      await setAdminTeams(sub, teams);
      pushToast({ title: t('org.admins.teamsSet', { sub }), tone: 'success' });
      setTeamsFor(null);
      setNonce((n) => n + 1);
    } catch (e) {
      pushToast({ title: t('org.admins.teamsFail'), body: String((e as Error).message), tone: 'error' });
    } finally { setBusy(null); }
  }

  const columns: Column<Admin>[] = [
    { id: 'sub', header: t('org.admins.colSub'), sortValue: (a) => a.sub, cell: (a) => <span class="mono">{a.sub}</span> },
    { id: 'email', header: t('org.admins.colEmail'), sortValue: (a) => a.email ?? '', cell: (a) => a.email || '—' },
    { id: 'role', header: t('org.admins.colRole'), sortValue: (a) => a.role,
      cell: (a) => canManage
        ? <Combobox label={t('org.admins.colRole')} value={a.role} options={ROLES.map((r) => ({ value: r, label: r }))} onChange={(r) => changeRole(a.sub, r)} />
        : <span class="org-role-chip">{a.role}</span> },
    { id: 'teams', header: t('org.admins.colTeams'),
      cell: (a) => (
        <span class="org-teams">
          {(a.teams && a.teams.length) ? a.teams.map((tm) => <span key={tm} class="org-team-chip">{tm === '*' ? t('org.admins.fleet') : tm}</span>) : <span class="trust-muted">{t('org.admins.fleet')}</span>}
          {canManage ? <button type="button" class="kit-btn-ghost" disabled={busy === a.sub} onClick={() => setTeamsFor(a)}>{t('org.admins.editTeams')}</button> : null}
        </span>
      ) },
    { id: 'created', header: t('org.admins.colCreated'), sortValue: (a) => a.created_at, cell: (a) => fmtDate(a.created_at) },
  ];

  return (
    <div class="org-adminsroles">
      <section class="panel org-admins" aria-labelledby="org-admins-h">
        <div class="panel-head">
          <h2 id="org-admins-h">{t('org.admins.title')}</h2>
          <span class="trust-live-dot">{t('trust.live')}</span>
        </div>
        {state.kind === 'loading' && <p class="trust-muted" role="status">{t('org.admins.loading')}</p>}
        {state.kind === 'error' && (
          <EmptyState icon="⚠" live
            title={state.status === 403 ? t('org.admins.forbidden') : state.status === 401 ? t('trust.signin') : t('org.admins.error')}
            body={state.status === 403 ? t('org.admins.forbiddenBody') : undefined}
            action={state.status !== 403 ? <button type="button" class="kit-btn-ghost" onClick={() => setNonce((n) => n + 1)}>{t('trust.retry')}</button> : undefined} />
        )}
        {state.kind === 'ok' && (
          state.items.length === 0
            ? <EmptyState icon="◫" title={t('org.admins.empty')} live />
            : <Table columns={columns} rows={state.items} rowKey={(a) => a.sub} caption={t('org.admins.title')}
                searchText={(a) => `${a.sub} ${a.email ?? ''} ${a.role}`} filterPlaceholder={t('org.admins.filter')} initialSort={{ col: 'role', dir: 'asc' }} />
        )}
        {!canManage && me ? <p class="trust-note">{t('org.admins.readonly')}</p> : null}
      </section>

      <PermissionMatrix />

      <Drawer open={!!teamsFor} onClose={() => setTeamsFor(null)} title={t('org.admins.teamsTitle')}>
        {teamsFor ? <TeamsEditor admin={teamsFor} busy={busy === teamsFor.sub} onSave={(teams) => saveTeams(teamsFor.sub, teams)} /> : null}
      </Drawer>
    </div>
  );
}

function TeamsEditor({ admin, busy, onSave }: { admin: Admin; busy: boolean; onSave: (teams: string[]) => void }) {
  const [teams, setTeams] = useState<string[]>(admin.teams ?? []);
  const [draft, setDraft] = useState('');
  const add = () => { const v = draft.trim(); if (v && !teams.includes(v)) setTeams([...teams, v]); setDraft(''); };
  return (
    <div class="org-teams-editor">
      <p class="trust-note">{t('org.admins.teamsHint', { sub: admin.sub })}</p>
      <ul class="org-team-list">
        {teams.length === 0 ? <li class="trust-muted">{t('org.admins.fleet')}</li> : teams.map((tm) => (
          <li key={tm} class="org-team-chip">{tm}<button type="button" class="kit-icon-btn" aria-label={t('org.admins.removeTeam', { team: tm })} onClick={() => setTeams(teams.filter((x) => x !== tm))}>✕</button></li>
        ))}
      </ul>
      <div class="org-team-add">
        <input class="kit-input" value={draft} placeholder={t('org.admins.addTeam')} aria-label={t('org.admins.addTeam')}
          onInput={(e) => setDraft((e.target as HTMLInputElement).value)}
          onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); add(); } }} />
        <button type="button" class="kit-btn-ghost" onClick={add}>{t('org.admins.add')}</button>
      </div>
      <div class="org-teams-save">
        <button type="button" class="trust-btn-ok" disabled={busy} onClick={() => onSave(teams)}>{t('org.admins.saveTeams')}</button>
      </div>
    </div>
  );
}

function PermissionMatrix() {
  return (
    <section class="panel org-matrix-panel" aria-labelledby="org-matrix-h">
      <div class="panel-head">
        <h2 id="org-matrix-h">{t('org.matrix.title')}</h2>
      </div>
      <p class="trust-note">{t('org.matrix.sub')}</p>
      <div class="org-matrix-scroll">
        <table class="org-matrix">
          <thead>
            <tr>
              <th scope="col">{t('org.matrix.role')}</th>
              {CAPS.map((c) => <th key={c} scope="col" class="org-matrix-cap"><span>{c}</span></th>)}
            </tr>
          </thead>
          <tbody>
            {ROLES.map((role) => (
              <tr key={role}>
                <th scope="row" class="org-matrix-rolecell">{role}</th>
                {CAPS.map((c) => (
                  <td key={c} class={roleHasCap(role, c) ? 'has' : 'no'}>
                    <span aria-label={roleHasCap(role, c) ? t('org.matrix.yes') : t('org.matrix.no')}>{roleHasCap(role, c) ? '●' : '·'}</span>
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}
