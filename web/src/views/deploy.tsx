// Deploy view (§B, VAL-DEPLOY-001..010): the AssignWizard (bind a config rev to
// one dev or the whole fleet, manual or periodic), the AssignmentList (with
// server-provided next_deploy_at + cadence for periodic runs and a manual Deploy
// button), the FourEyesApproval queue (a distinct admin must co-sign a fleet-wide
// change; the requester's approve control is disabled), and the DeployHistory log.
//
// A fleet-wide "*" assign returns a PENDING approval and does not execute until a
// second admin approves (VAL-DEPLOY-003). Manual deploy is the ONLY client deploy
// trigger (VAL-DEPLOY-007); periodic runs fire server-side (VAL-DEPLOY-008) — this
// view runs NO timer. Deploy controls are disabled under a fleet freeze or offline.
import { useEffect, useState } from 'preact/hooks';
import {
  approveApproval,
  createAssignment,
  deleteAssignment,
  deployAssignment,
  getConfigRevs,
  getFleet,
  listApprovals,
  listAssignments,
  listDeploys,
  rejectApproval,
} from '../api.js';
import { freeze, offline } from '../store.jsx';
import { sessionState } from '../session.jsx';
import { acquire, release } from '../sse.js';
import { t, fmtDate } from '../i18n.js';
import {
  approvalTitle,
  buildAssignPayload,
  cadenceLabel,
  canApprove,
  deployDisabled,
  isPeriodic,
  nextDeployLabel,
  selfApprovalReason,
  validateAssignForm,
  windowSummary,
  type AssignForm,
} from '../deploy/model.js';
import type { Approval, Assignment, ConfigRev, DeployRecord, DevState } from '../api.gen.js';
import { addCatalog } from '../i18n.js';
import { deployCatalog } from '../i18n/deploy.js';

// This view's strings ride THIS chunk, not the first-paint catalog (board #15).
// Merged at module eval — before any component below renders.
addCatalog(deployCatalog);

export function DeployView() {
  const [assignments, setAssignments] = useState<Assignment[]>([]);
  const [approvals, setApprovals] = useState<Approval[]>([]);
  const [deploys, setDeploys] = useState<DeployRecord[]>([]);
  const [configs, setConfigs] = useState<ConfigRev[]>([]);
  const [devs, setDevs] = useState<DevState[]>([]);
  const [state, setState] = useState<'loading' | 'ok' | 'forbidden' | 'error'>('loading');

  async function reload() {
    try {
      const [as, ap, dp] = await Promise.all([listAssignments(), listApprovals(), listDeploys()]);
      setAssignments(as);
      setApprovals(ap);
      setDeploys(dp);
      setState('ok');
    } catch (e) {
      if (String(e).includes('403')) setState('forbidden');
      else setState('error');
    }
  }

  useEffect(() => {
    // Acquire the single live SSE channel so a `freeze` event flips the banner +
    // disables deploy in THIS session too (VAL-DEPLOY-012), even on the deploy page.
    acquire();
    void reload();
    // Wizard picker sources (best-effort; a picker stays empty on failure).
    void getConfigRevs().then(setConfigs).catch(() => {});
    void getFleet().then((r) => setDevs(r.page?.devs || [])).catch(() => {});
    return () => release();
  }, []);

  if (state === 'forbidden') {
    return (
      <div class="view-deploy">
        <h2>{t('deploy.heading')}</h2>
        <p class="warn" data-deploy-forbidden="1">
          {t('deploy.forbidden')}
        </p>
      </div>
    );
  }

  const mySub = sessionState.value?.sub || '';

  return (
    <div class="view-deploy" data-view="deploy">
      <h2>{t('deploy.heading')}</h2>
      {state === 'loading' && <p class="muted" data-deploy-loading="1">{t('deploy.loading')}</p>}
      {state === 'error' && <p class="warn">{t('deploy.surfaceUnavailable')}</p>}
      <AssignWizard configs={configs} devs={devs} onDone={reload} />
      <FourEyesApproval approvals={approvals} mySub={mySub} onDone={reload} />
      <AssignmentList assignments={assignments} onDone={reload} />
      <DeployHistory deploys={deploys} />
    </div>
  );
}

// ---- AssignWizard (VAL-DEPLOY-001/002/010) ----------------------------------

function AssignWizard({
  configs,
  devs,
  onDone,
}: {
  configs: ConfigRev[];
  devs: DevState[];
  onDone: () => void | Promise<void>;
}) {
  const [f, setFormState] = useState<AssignForm>({
    targetKind: 'dev',
    devId: '',
    configId: '',
    rev: '',
    mode: 'manual',
    every: '24h',
    window: { days: [], start: '', end: '', tz: '' },
  });
  const [note, setNote] = useState('');
  const [busy, setBusy] = useState(false);
  const disabled = deployDisabled(freeze.value.active, offline.value);
  const errs = validateAssignForm(f);

  function setForm(patch: Partial<AssignForm>) {
    setFormState((cur) => ({ ...cur, ...patch }));
  }
  function setWindow(patch: Partial<NonNullable<AssignForm['window']>>) {
    setFormState((cur) => ({ ...cur, window: { ...(cur.window || { days: [], start: '', end: '', tz: '' }), ...patch } }));
  }

  // A config-rev pick sets both config_id and rev from one selection.
  function pickConfig(id: string) {
    const cr = configs.find((c) => c.id === id);
    if (cr) setForm({ configId: cr.config_id, rev: cr.rev });
  }

  async function submit() {
    if (errs.length > 0) return;
    setBusy(true);
    setNote('');
    try {
      const res = await createAssignment(buildAssignPayload(f));
      if (res.status === 202) {
        setNote(t('deploy.assign.queued'));
      } else if (res.status === 201) {
        setNote(t('deploy.assign.created'));
      } else {
        setNote(t('deploy.assign.failed', { reason: res.error || res.status }));
      }
      await onDone();
    } catch {
      // Only claim "offline" when we actually are; a request that fails while
      // online is a different failure the operator shouldn't misread (P2-23).
      setNote(offline.value ? t('deploy.assign.failedOffline') : t('deploy.assign.failedNetwork'));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section class="assign-wizard card" data-assign-wizard="1">
      <h3>{t('deploy.assign.title')}</h3>
      <div class="field">
        <label>{t('deploy.assign.target')}</label>
        <label>
          <input
            type="radio"
            name="target-kind"
            data-target-kind="dev"
            checked={f.targetKind === 'dev'}
            onChange={() => setForm({ targetKind: 'dev' })}
          />{' '}
          {t('deploy.assign.oneDevice')}
        </label>
        <label>
          <input
            type="radio"
            name="target-kind"
            data-target-kind="all"
            checked={f.targetKind === 'all'}
            onChange={() => setForm({ targetKind: 'all' })}
          />{' '}
          {t('deploy.assign.allDevices')}
        </label>
      </div>

      {f.targetKind === 'dev' && (
        <div class="field">
          <label for="assign-dev">{t('deploy.assign.device')}</label>
          <select
            id="assign-dev"
            data-assign-dev="1"
            value={f.devId}
            onChange={(e) => setForm({ devId: (e.target as HTMLSelectElement).value })}
          >
            <option value="">{t('deploy.assign.chooseDevice')}</option>
            {devs.map((d) => (
              <option key={d.dev_id} value={d.dev_id}>
                {d.name || d.dev_id} ({d.dev_id})
              </option>
            ))}
          </select>
        </div>
      )}

      <div class="field">
        <label for="assign-config">{t('deploy.assign.configRevision')}</label>
        <select
          id="assign-config"
          data-assign-config="1"
          onChange={(e) => pickConfig((e.target as HTMLSelectElement).value)}
        >
          <option value="">{t('deploy.assign.chooseConfigRev')}</option>
          {configs.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name} · {c.rev.slice(0, 10)}
              {c.is_org_default ? ' ★' : ''}
            </option>
          ))}
        </select>
      </div>

      <div class="field">
        <label for="assign-mode">{t('deploy.assign.deployMode')}</label>
        <select
          id="assign-mode"
          data-assign-mode="1"
          value={f.mode}
          onChange={(e) => setForm({ mode: (e.target as HTMLSelectElement).value as 'manual' | 'periodic' })}
        >
          <option value="manual">{t('deploy.assign.modeManual')}</option>
          <option value="periodic">{t('deploy.assign.modePeriodic')}</option>
        </select>
      </div>

      {f.mode === 'periodic' && (
        <>
          <div class="field">
            <label for="assign-cadence">{t('deploy.assign.cadence')}</label>
            <input
              id="assign-cadence"
              data-assign-cadence="1"
              type="text"
              placeholder="24h"
              value={f.every}
              onInput={(e) => setForm({ every: (e.target as HTMLInputElement).value })}
            />
          </div>
          <fieldset class="field window-editor" data-window-editor="1">
            <legend>{t('deploy.assign.windowLegend')}</legend>
            <div class="window-days">
              {['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'].map((d) => {
                const on = (f.window?.days || []).includes(d);
                return (
                  <label key={d}>
                    <input
                      type="checkbox"
                      data-window-day={d}
                      checked={on}
                      onChange={() => {
                        const days = new Set(f.window?.days || []);
                        if (on) days.delete(d);
                        else days.add(d);
                        setWindow({ days: [...days] });
                      }}
                    />
                    {d}
                  </label>
                );
              })}
            </div>
            <input
              data-window-start="1"
              type="text"
              aria-label={t('deploy.window-start')}
              placeholder="09:00"
              value={f.window?.start || ''}
              onInput={(e) => setWindow({ start: (e.target as HTMLInputElement).value })}
            />
            <input
              data-window-end="1"
              type="text"
              aria-label={t('deploy.window-end')}
              placeholder="17:00"
              value={f.window?.end || ''}
              onInput={(e) => setWindow({ end: (e.target as HTMLInputElement).value })}
            />
            <input
              data-window-tz="1"
              type="text"
              aria-label={t('deploy.window-tz')}
              placeholder="America/New_York"
              value={f.window?.tz || ''}
              onInput={(e) => setWindow({ tz: (e.target as HTMLInputElement).value })}
            />
          </fieldset>
        </>
      )}

      <button
        class="btn btn-primary"
        data-assign-submit="1"
        disabled={busy || disabled || errs.length > 0}
        title={disabled ? t('deploy.assign.disabledTitle') : errs.join('; ')}
        onClick={() => void submit()}
      >
        {f.targetKind === 'all' ? t('deploy.assign.submitAll') : t('deploy.assign.submitDevice')}
      </button>
      {errs.length > 0 && <span class="muted"> {errs.join('; ')}</span>}
      {note && (
        <p class="muted" data-assign-result="1" role="status" aria-live="polite">
          {note}
        </p>
      )}
    </section>
  );
}

// ---- FourEyesApproval (VAL-DEPLOY-004/005/006) ------------------------------

function FourEyesApproval({
  approvals,
  mySub,
  onDone,
}: {
  approvals: Approval[];
  mySub: string;
  onDone: () => void | Promise<void>;
}) {
  const [note, setNote] = useState('');
  const pending = approvals.filter((a) => a.state === 'pending');

  async function act(id: string, action: 'approve' | 'reject') {
    setNote('');
    try {
      const resp = action === 'approve' ? await approveApproval(id) : await rejectApproval(id);
      if (resp.status === 403) setNote(t('deploy.approvals.distinctRequired'));
      else if (!resp.ok) setNote(t('deploy.approvals.actionFailed', { action, status: resp.status }));
      await onDone();
    } catch {
      setNote(t('deploy.approvals.actionFailedOffline', { action }));
    }
  }

  return (
    <section class="four-eyes card" data-four-eyes="1">
      <h3>
        {t('deploy.approvals.title')} <span class="muted">({pending.length})</span>
      </h3>
      {pending.length === 0 && <p class="muted">{t('deploy.approvals.empty')}</p>}
      <ul class="approval-list">
        {pending.map((a) => {
          const mine = a.approved_by === mySub;
          const allow = canApprove(a, mySub);
          return (
            <li key={a.id} class="approval-row" data-approval-id={a.id} data-requester={a.approved_by}>
              <div class="approval-main">
                <div class="approval-head">
                  <span class="approval-kind">{approvalTitle(a)}</span>
                  <span class="four-pill-b">{t('approvals.four_eyes')}</span>
                </div>
                <div class="approval-meta">
                  {t('deploy.approvals.target', { target: a.target || '—' })} <b class="approval-who">{a.approved_by}</b>
                  {mine ? t('deploy.approvals.you') : ''}
                </div>
                {mine && <span class="approval-selfnote">{t('approvals.needs_other')}</span>}
              </div>
              <div class="approval-acts">
                <button
                  class="btn btn-primary"
                  data-approve-btn={a.id}
                  disabled={!allow}
                  title={allow ? t('deploy.approvals.cosignTitle') : selfApprovalReason(a, mySub)}
                  onClick={() => void act(a.id, 'approve')}
                >
                  {t('deploy.approvals.approve')}
                </button>
                <button class="btn btn-quiet" data-reject-btn={a.id} onClick={() => void act(a.id, 'reject')}>
                  {t('deploy.approvals.reject')}
                </button>
              </div>
            </li>
          );
        })}
      </ul>
      {note && <p class="warn" data-four-eyes-note="1" role="status" aria-live="polite">{note}</p>}
    </section>
  );
}

// ---- AssignmentList (VAL-DEPLOY-007/009) ------------------------------------

function AssignmentList({
  assignments,
  onDone,
}: {
  assignments: Assignment[];
  onDone: () => void | Promise<void>;
}) {
  const [note, setNote] = useState('');
  const disabled = deployDisabled(freeze.value.active, offline.value);

  async function deploy(id: string) {
    setNote('');
    try {
      const resp = await deployAssignment(id);
      if (resp.status === 409) setNote(t('deploy.list.pendingBlocked'));
      else if (!resp.ok) setNote(t('deploy.list.deployFailed', { status: resp.status }));
      else setNote(t('deploy.list.deployed'));
      await onDone();
    } catch {
      setNote(t('deploy.list.deployFailedOffline'));
    }
  }
  async function remove(id: string) {
    setNote('');
    try {
      await deleteAssignment(id);
      await onDone();
    } catch {
      // A failed delete must not vanish silently — the row stays and the operator
      // needs to know it's still assigned (P1-12).
      setNote(t('deploy.list.deleteFailed'));
    }
  }

  return (
    <section class="assignment-list card" data-assignment-list="1">
      <h3>{t('deploy.list.title')}</h3>
      {assignments.length === 0 && <p class="muted">{t('deploy.list.empty')}</p>}
      <div class="table-scroll">
      <table class="assign-table">
        <thead>
          <tr>
            <th>{t('deploy.list.colTarget')}</th>
            <th>{t('deploy.list.colConfigRev')}</th>
            <th>{t('deploy.list.colMode')}</th>
            <th>{t('deploy.list.colCadence')}</th>
            <th>{t('deploy.list.colNextRun')}</th>
            <th>{t('deploy.list.colWindow')}</th>
            <th>{t('deploy.list.colState')}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          {assignments.map((a) => (
            <tr key={a.id} data-assignment-id={a.id} data-assignment-state={a.state}>
              <td>{a.target}</td>
              <td class="mono">{a.rev.slice(0, 10)}</td>
              <td>{a.deploy?.mode}</td>
              <td data-cadence={a.deploy?.cadence?.every || ''}>
                {isPeriodic(a) ? cadenceLabel(a.deploy?.cadence?.every) : '—'}
              </td>
              <td data-next-deploy={a.next_deploy_at || ''}>
                {isPeriodic(a) ? nextDeployLabel(a.next_deploy_at) : '—'}
              </td>
              <td>{windowSummary(a.window) || '—'}</td>
              <td>
                <span class={a.state === 'pending' ? 'badge badge-pending' : 'badge badge-active'}>{a.state}</span>
              </td>
              <td>
                {a.deploy?.mode === 'manual' && a.state === 'active' && (
                  <button
                    class="btn btn-primary"
                    data-deploy-btn={a.id}
                    disabled={disabled}
                    title={disabled ? t('deploy.list.deployDisabledTitle') : t('deploy.list.deployNowTitle')}
                    onClick={() => void deploy(a.id)}
                  >
                    {t('deploy.list.deploy')}
                  </button>
                )}{' '}
                <button class="btn btn-quiet" data-assign-delete={a.id} onClick={() => void remove(a.id)}>
                  {t('deploy.list.delete')}
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      </div>
      {note && <p class="muted" data-deploy-note="1" role="status" aria-live="polite">{note}</p>}
    </section>
  );
}

// ---- DeployHistory (VAL-DEPLOY history) -------------------------------------

function DeployHistory({ deploys }: { deploys: DeployRecord[] }) {
  return (
    <section class="deploy-history card" data-deploy-history="1">
      <h3>
        {t('deploy.history.title')} <span class="muted">({deploys.length})</span>
      </h3>
      {deploys.length === 0 && <p class="muted">{t('deploy.history.empty')}</p>}
      <div class="table-scroll">
      <table class="deploy-table">
        <thead>
          <tr>
            <th>{t('deploy.history.colWhen')}</th>
            <th>{t('deploy.history.colTarget')}</th>
            <th>{t('deploy.history.colConfigRev')}</th>
            <th>{t('deploy.history.colMode')}</th>
            <th>{t('deploy.history.colBy')}</th>
          </tr>
        </thead>
        <tbody>
          {deploys.map((d) => (
            <tr key={d.id} data-deploy-row={d.id} data-deploy-mode={d.mode}>
              <td>{fmtDate(d.at)}</td>
              <td>{d.target}</td>
              <td class="mono">{d.rev.slice(0, 10)}</td>
              <td>{d.mode}</td>
              <td>{d.actor}</td>
            </tr>
          ))}
        </tbody>
      </table>
      </div>
    </section>
  );
}
