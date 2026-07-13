// Teams management view (VAL-SPA-TEAMS-UI-001): makes the Teams tier VISIBLE.
// The server has had team scoping since 438ac0f (CanTarget/TeamAdmin) and the
// admin roster API since revamp B2 (GET /v1/admins, PUT /v1/admins/{sub}/teams),
// but the SPA carried only dead literals ('team-admin' session role, team_id on
// DevState). This view is the live UI over that tier:
//
//  - Teams roster: the org's team list, derived — a team is a label, not an
//    entity (no /v1/teams table): every team an admin is scoped to plus every
//    team_id a device reports, with per-team device counts and a one-click
//    "view in fleet" that applies the fleet team filter.
//  - Admin roster: sub / role / delegated team scope, with an inline editor
//    that PUTs the new scope. A team-scoped role (team-admin, approver) with
//    an empty scope is flagged: it fails closed on CanTarget (GAP-005).
//
// CapManageAdmins-gated server-side; a 403 renders the forbidden state
// (hiding client-side is UX, not security — session.tsx).
import { useEffect, useState } from 'preact/hooks';
import { listAdmins, setAdminTeams } from '../api.js';
import type { Admin } from '../api.gen.js';
import { devIds, devSignal, teamFilter } from '../store.jsx';
import { LoadError } from '../components/loaderror.jsx';
import { t } from '../i18n.js';
import { navigate } from '../router.jsx';
import { addCatalog } from '../i18n.js';
import { teamsCatalog } from '../i18n/teams.js';

// This view's strings ride THIS chunk, not the first-paint catalog (board #15).
// Merged at module eval — before any component below renders.
addCatalog(teamsCatalog);

// TEAM_SCOPED are the roles whose capabilities act only within their delegated
// teams — the 'team-admin' tier the session role union declares (session.tsx).
const TEAM_SCOPED = ['team-admin', 'approver'];

/** teamRoster derives the org's team list: admin scopes ∪ device team_ids,
 * sorted; "*" is fleet scope, not a team. */
function teamRoster(admins: Admin[]): string[] {
  const teams = new Set<string>();
  for (const a of admins) for (const tm of a.teams || []) if (tm !== '*') teams.add(tm);
  for (const id of devIds.value) {
    const tid = devSignal(id).value.team_id;
    if (tid) teams.add(tid);
  }
  return Array.from(teams).sort();
}

export function TeamsView() {
  const [admins, setAdmins] = useState<Admin[]>([]);
  const [state, setState] = useState<'loading' | 'ok' | 'forbidden' | 'error'>('loading');

  async function reload() {
    setState((s) => (s === 'ok' ? s : 'loading'));
    try {
      setAdmins(await listAdmins());
      setState('ok');
    } catch (e) {
      if (String(e).includes('403')) setState('forbidden');
      else setState('error');
    }
  }

  useEffect(() => {
    void reload();
  }, []);

  if (state === 'forbidden') {
    return (
      <div class="view-teams" data-view="teams">
        <h2>{t('teams.title')}</h2>
        <p class="warn" data-teams-forbidden="1">{t('teams.forbidden')}</p>
      </div>
    );
  }

  const teams = teamRoster(admins);
  const devsByTeam = new Map<string, number>();
  for (const id of devIds.value) {
    const tid = devSignal(id).value.team_id;
    if (tid) devsByTeam.set(tid, (devsByTeam.get(tid) ?? 0) + 1);
  }

  return (
    <div class="view-teams" data-view="teams">
      <h2>{t('teams.title')}</h2>
      {state === 'loading' && <p class="muted" data-teams-loading="1">{t('teams.loading')}</p>}
      {state === 'error' && <LoadError onRetry={reload} />}
      {state === 'ok' && (
        <>
          <section aria-label={t('teams.rosterHeading')}>
            <h3>
              {t('teams.rosterHeading')} <span class="muted">({teams.length})</span>
            </h3>
            {teams.length === 0 ? (
              <p class="muted" data-teams-empty="1">{t('teams.empty')}</p>
            ) : (
              <ul class="approval-list" data-teams-roster="1">
                {teams.map((tm) => (
                  <li key={tm} class="approval-row" data-team={tm}>
                    <div class="approval-main">
                      <b>{tm}</b>{' '}
                      <span class="muted">{t('teams.devCount', { count: devsByTeam.get(tm) ?? 0 })}</span>
                    </div>
                    <button
                      class="btn btn-quiet"
                      data-action="team-fleet"
                      data-team-link={tm}
                      onClick={() => {
                        teamFilter.value = tm;
                        navigate('/fleet');
                      }}
                    >
                      {t('teams.viewInFleet')}
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </section>
          <section aria-label={t('teams.adminsHeading')}>
            <h3>
              {t('teams.adminsHeading')} <span class="muted">({admins.length})</span>
            </h3>
            <p class="muted">{t('teams.scopedHint')}</p>
            <ul class="approval-list" data-admins-roster="1">
              {admins.map((a) => (
                <AdminRow key={a.sub} admin={a} onSaved={reload} />
              ))}
            </ul>
          </section>
        </>
      )}
    </div>
  );
}

// AdminRow renders one principal + the inline team-scope editor. The scope is
// edited as a comma-separated list ("*" = fleet) and saved via
// PUT /v1/admins/{sub}/teams; the server response is the source of truth
// (reload on success), never an optimistic merge.
function AdminRow({ admin, onSaved }: { admin: Admin; onSaved: () => Promise<void> }) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState('');
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState('');

  const scoped = TEAM_SCOPED.includes(admin.role);
  const teams = admin.teams || [];
  const noScope = scoped && teams.length === 0;

  async function save() {
    const next = draft.split(',').map((s) => s.trim()).filter(Boolean);
    setBusy(true);
    setNote('');
    try {
      const resp = await setAdminTeams(admin.sub, next);
      if (!resp.ok) {
        setNote(t('teams.saveFailed', { status: resp.status }));
        return;
      }
      setEditing(false);
      await onSaved();
    } catch {
      setNote(t('teams.saveOffline'));
    } finally {
      setBusy(false);
    }
  }

  return (
    <li class="approval-row" data-admin={admin.sub} data-admin-role={admin.role}>
      <div class="approval-main">
        <div class="approval-head">
          <b>{admin.email || admin.sub}</b>
          <span class="four-pill-b" data-role-pill={admin.role}>{admin.role}</span>
        </div>
        <div class="approval-meta" data-admin-teams={teams.join(',')}>
          {teams.length > 0
            ? t('teams.scope', { teams: teams.join(', ') })
            : t('teams.scopeNone')}
        </div>
        {noScope && (
          <span class="warn" data-admin-noscope="1">{t('teams.noScopeWarn')}</span>
        )}
        {note && <span class="warn" data-admin-note="1">{note}</span>}
      </div>
      <div class="approval-acts">
        {!editing ? (
          <button
            class="btn btn-quiet"
            data-action="edit-teams"
            onClick={() => {
              setDraft(teams.join(', '));
              setNote('');
              setEditing(true);
            }}
          >
            {t('teams.assign')}
          </button>
        ) : (
          <>
            <input
              type="text"
              data-teams-input={admin.sub}
              value={draft}
              placeholder={t('teams.placeholder')}
              aria-label={t('teams.inputLabel', { sub: admin.sub })}
              onInput={(e) => setDraft((e.currentTarget as HTMLInputElement).value)}
            />
            <button
              class="btn btn-primary"
              data-action="save-teams"
              disabled={busy}
              onClick={() => void save()}
            >
              {t('teams.save')}
            </button>
            <button class="btn btn-quiet" data-action="cancel-teams" disabled={busy} onClick={() => setEditing(false)}>
              {t('teams.cancel')}
            </button>
          </>
        )}
      </div>
    </li>
  );
}
