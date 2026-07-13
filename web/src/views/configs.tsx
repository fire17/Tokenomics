// Config editor + diff + assignment (W-SPA-CONFIG).
//
//  - ConfigList (VAL-CONFIG-001): named config revs, ★ on the org-default rev.
//  - Editor: a SchemaForm generated from the openapi Policy schema
//    (VAL-CONFIG-006) + a Raw JSON advanced tab that round-trips unknown fields
//    (VAL-CONFIG-007). Both bind the SAME in-memory policy object.
//  - Edit → debounce 250ms → client lint (cheap gate, VAL-CONFIG-008) →
//    single-flight POST /preview (VAL-CONFIG-009).
//  - DiffView: the server-authored structured PolicyDiff (VAL-CONFIG-010/011),
//    the affected-dev count (VAL-CONFIG-014), the aggregate before→after arc
//    (VAL-CONFIG-016), per-dev DeltaPills verbatim (VAL-CONFIG-012), the VERBATIM
//    formula (VAL-CONFIG-013), and the no-spend caveat (VAL-CONFIG-015). It
//    RE-DERIVES NOTHING.
//  - Assignment: set/clear the org default via four-eyes (VAL-CONFIG-004/005) and
//    a co-sign queue.
import { useEffect, useMemo, useRef } from 'preact/hooks';
import { t } from '../i18n.js';
import { can, sessionState } from '../session.jsx';
import { offline } from '../store.jsx';
import { ConfirmDialog } from '../components/confirmdialog.jsx';
import {
  affectedCount,
  aggregateArc,
  deltaPillText,
  fmtMult,
  formulaText,
  renderableDiff,
  schemaFormFields,
  serializePolicy,
  spendCaveat,
  type SchemaField,
} from '../config/model.js';
import { PreviewController } from '../config/preview.js';
import {
  clearOrgDefault,
  deleteConfig,
  getConfigs,
  getPolicySchema,
  previewConfig,
  saveConfig,
  setOrgDefault,
  type Approval,
} from '../config/api.js';
// Approvals client is unified in api.ts (W-SPA-APPROVALS-INBOX); config/api.ts's
// duplicate pair was removed. getApprovals is api.ts's listApprovals.
import { rollbackConfig, listApprovals as getApprovals, approveApproval } from '../api.js';
import { navGuard } from '../router.jsx';
import {
  cacheRevs,
  configNotice,
  configRevs,
  editorBaseId,
  editorDirty,
  editorPolicy,
  lintErrors,
  orgDefaultId,
  policySchema,
  previewPending,
  previewResult,
} from '../config/store.js';
import { useState } from 'preact/hooks';
import { addCatalog } from '../i18n.js';
import { configsCatalog } from '../i18n/configs.js';

// This view's strings ride THIS chunk, not the first-paint catalog (board #15).
// Merged at module eval — before any component below renders.
addCatalog(configsCatalog);

// failNotice surfaces a human, i18n'd failure on the shared config notice while
// keeping the raw exception/status in the console for operators — a caught error
// object must never render into the DOM (P0: raw-exception leak).
function failNotice(key: string, detail?: unknown): void {
  configNotice.value = t(key);
  if (detail !== undefined) console.error(key, detail);
}

export function ConfigsView() {
  const [approvals, setApprovals] = useState<Approval[]>([]);
  // Loading state (VAL-SPA-LOADERR-001): true until the initial schema+configs
  // fetch settles, so the first paint is an explicit loader, not a false-empty.
  const [loading, setLoading] = useState(true);

  const controller = useRef<PreviewController | null>(null);
  if (!controller.current) {
    controller.current = new PreviewController({
      schema: () => policySchema.value,
      fetchPreview: (policy, signal) => previewConfig(editorBaseId.value, policy, signal),
      onPending: () => {
        previewPending.value = true;
      },
      onResult: (pv) => {
        previewPending.value = false;
        lintErrors.value = [];
        previewResult.value = pv;
      },
      onLintError: (errs) => {
        previewPending.value = false;
        previewResult.value = null;
        lintErrors.value = errs;
      },
      onError: () => {
        previewPending.value = false;
      },
    });
  }

  useEffect(() => {
    void (async () => {
      try {
        policySchema.value = await getPolicySchema();
      } catch {
        /* schema optional; SchemaForm degrades to the raw tab */
      }
      await refreshConfigs();
      if (can('approve')) await refreshApprovals();
      setLoading(false);
    })();
    // Unsaved-edit guard (VAL-CONFIG-LINTGUARD-001): warn before discarding a
    // dirty editor — beforeunload for reload/close, navGuard for in-app nav.
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      if (editorDirty.value) {
        e.preventDefault();
        e.returnValue = '';
      }
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    navGuard.value = () => !editorDirty.value || window.confirm(t('configs.unsaved-guard'));
    return () => {
      controller.current?.cancel();
      window.removeEventListener('beforeunload', onBeforeUnload);
      navGuard.value = null;
      editorDirty.value = false;
    };
  }, []);

  async function refreshConfigs() {
    try {
      const res = await getConfigs();
      configRevs.value = res.config_revs || [];
      orgDefaultId.value = res.org_default_id || '';
      cacheRevs(configRevs.value);
    } catch {
      /* offline: the shell shows the staleness banner */
    }
  }

  async function refreshApprovals() {
    try {
      setApprovals(await getApprovals());
    } catch (e) {
      // 403 = caller isn't an approver (expected — the queue simply stays empty);
      // anything else is a real fetch failure worth a console breadcrumb, not a
      // silent swallow that hides an outage behind "no approvals" (P2-24).
      if (!String(e).includes('403')) console.error('refreshApprovals', e);
    }
  }

  function editPolicy(next: Record<string, unknown>) {
    editorPolicy.value = next;
    editorDirty.value = true;
    controller.current?.schedule(next);
  }

  const canWrite = can('config_write') && !offline.value;

  return (
    <div class="view-configs" data-offline={offline.value ? '1' : '0'}>
      <h2>{t('configs.title')}</h2>
      {loading && (
        <p class="muted" data-configs-loading="1" role="status">
          {t('configs.loading')}
        </p>
      )}
      <div class="config-layout">
        <ConfigList
          onEdit={(id, policy) => {
            editorBaseId.value = id;
            editPolicy(structuredClonePolicy(policy));
            editorDirty.value = false; // loading a rev is not a user edit
          }}
          onRefresh={refreshConfigs}
          canWrite={canWrite}
        />
        <div class="config-editor-col">
          <Editor onChange={editPolicy} onSave={refreshConfigs} canWrite={canWrite} />
          <DiffView />
        </div>
      </div>
      <AssignWizard
        approvals={approvals}
        onChange={async () => {
          await refreshConfigs();
          await refreshApprovals();
        }}
        canWrite={canWrite}
      />
    </div>
  );
}

// ---- ConfigList (VAL-CONFIG-001/003) -----------------------------------------

function ConfigList({
  onEdit,
  onRefresh,
  canWrite,
}: {
  onEdit: (id: string, policy: Record<string, unknown>) => void;
  onRefresh: () => void;
  canWrite: boolean;
}) {
  const revs = configRevs.value;
  const defId = orgDefaultId.value;
  const canDeploy = can('deploy');
  // Rollback (free-win): re-assign a prior immutable rev as the org default and
  // re-issue every device's re-signed DesiredState. High-impact → confirm first.
  const [confirmRollback, setConfirmRollback] = useState<{ configId: string; rev: string; name: string } | null>(null);

  async function doRollback(configId: string, rev: string) {
    try {
      const resp = await rollbackConfig(configId, rev);
      const body = (await resp.json().catch(() => ({}))) as Record<string, unknown>;
      if (resp.ok) {
        configNotice.value = `rolled back to ${rev.slice(0, 8)} · ${(body.reissued as number) ?? 0} device(s) re-issued`;
        onRefresh();
      } else {
        failNotice('configs.rollback-failed', (body.error as string) || resp.status);
      }
    } catch (e) {
      failNotice('configs.rollback-failed', e);
    }
  }

  return (
    <div class="config-list" data-testid="config-list">
      <h3>{t('configs.named-configs')}</h3>
      {revs.length === 0 && <p class="muted">{t('configs.empty')}</p>}
      <ul>
        {revs.map((r) => {
          const isDefault = r.is_org_default || r.id === defId;
          return (
            <li key={r.id} data-config-rev={r.id} data-config-id={r.config_id} data-org-default={isDefault ? '1' : '0'}>
              {isDefault && (
                <span class="star" data-star title="Org default">
                  ★
                </span>
              )}
              <span class="config-name">{r.name}</span>
              <code class="config-rev">{r.rev.slice(0, 8)}</code>
              {r.draft && <span class="chip chip-draft">{t('configs.draft')}</span>}
              <button class="btn btn-quiet" data-action="edit-config" onClick={() => onEdit(r.id, r.policy)}>
                {t('configs.edit')}
              </button>
              {/* Rollback to this prior rev (CapDeploy; spine re-signs + audits). */}
              {canDeploy && !isDefault && (
                <button
                  class="btn btn-quiet"
                  data-action="rollback-config"
                  title={t('configs.rollback-title')}
                  onClick={() => setConfirmRollback({ configId: r.config_id, rev: r.rev, name: r.name })}
                >
                  {t('configs.rollback')}
                </button>
              )}
              {canWrite && (
                <button
                  class="btn btn-quiet"
                  data-action="delete-config"
                  onClick={async () => {
                    try {
                      await deleteConfig(r.id);
                      onRefresh();
                    } catch (e) {
                      failNotice('configs.delete-failed', e);
                    }
                  }}
                >
                  {t('configs.delete')}
                </button>
              )}
            </li>
          );
        })}
      </ul>
      {confirmRollback && (
        <ConfirmDialog
          title={t('configs.rollback-confirm-title')}
          message={t('configs.rollback-confirm-body', { rev: confirmRollback.rev.slice(0, 8), name: confirmRollback.name })}
          confirmLabel={t('configs.rollback')}
          danger
          onConfirm={() => {
            const { configId, rev } = confirmRollback;
            setConfirmRollback(null);
            void doRollback(configId, rev);
          }}
          onCancel={() => setConfirmRollback(null)}
        />
      )}
    </div>
  );
}

// ---- Editor: SchemaForm + Raw tab (VAL-CONFIG-006/007) -----------------------

function Editor({
  onChange,
  onSave,
  canWrite,
}: {
  onChange: (p: Record<string, unknown>) => void;
  onSave: () => void;
  canWrite: boolean;
}) {
  const [tab, setTab] = useState<'form' | 'raw'>('form');
  const [name, setName] = useState('');
  const [rawText, setRawText] = useState('');
  const [rawErr, setRawErr] = useState('');

  const fields = useMemo(() => schemaFormFields(policySchema.value), [policySchema.value]);
  const policy = editorPolicy.value;

  // Keep the raw text in sync when the SchemaForm edits the shared object.
  useEffect(() => {
    if (tab === 'raw') setRawText(serializePolicy(policy));
  }, [tab]);

  return (
    <div class="config-editor" data-testid="config-editor">
      <div class="editor-tabs">
        <button class={`tab ${tab === 'form' ? 'active' : ''}`} data-tab="form" onClick={() => setTab('form')}>
          {t('configs.tab-form')}
        </button>
        <button class={`tab ${tab === 'raw' ? 'active' : ''}`} data-tab="raw" onClick={() => setTab('raw')}>
          {t('configs.tab-raw')}
        </button>
      </div>

      {tab === 'form' ? (
        <div class="schema-form" data-testid="schema-form">
          {fields.length === 0 && <p class="muted">{t('configs.schema-unavailable')}</p>}
          {fields.map((f) => (
            <SchemaControl key={f.name} field={f} policy={policy} onChange={onChange} />
          ))}
        </div>
      ) : (
        <div class="raw-tab" data-testid="raw-tab">
          <textarea
            class="raw-json"
            data-raw-json
            aria-label={t('configs.raw-json-label')}
            value={rawText}
            spellcheck={false}
            onInput={(e) => {
              const text = (e.target as HTMLTextAreaElement).value;
              setRawText(text);
              try {
                const obj = JSON.parse(text);
                setRawErr('');
                onChange(obj as Record<string, unknown>); // whole object → unknown fields preserved
              } catch (err) {
                // JSON.parse only throws SyntaxError; its message ("… at
                // position N") is a genuine editing aid and carries no internal
                // detail — surface it under human framing, never a raw String(err).
                setRawErr(err instanceof Error ? err.message : '');
              }
            }}
          />
          {rawErr && (
            <p class="warn" data-raw-error>
              {t('configs.raw-invalid', { detail: rawErr })}
            </p>
          )}
        </div>
      )}

      <div class="editor-actions">
        <input
          class="config-name-input"
          data-config-name
          aria-label={t('configs.name-label')}
          placeholder="config name"
          value={name}
          onInput={(e) => setName((e.target as HTMLInputElement).value)}
        />
        {editorDirty.value && (
          <span class="editing-indicator" data-editing-indicator>
            {t('configs.unsaved')}
          </span>
        )}
        <button
          class="btn btn-primary"
          data-action="save-config"
          // Block Save while the client lint fails (VAL-CONFIG-LINTGUARD-001).
          disabled={!canWrite || lintErrors.value.length > 0}
          onClick={async () => {
            if (lintErrors.value.length > 0) return;
            try {
              const res = await saveConfig(name || 'Untitled', editorPolicy.value);
              configNotice.value = res.created ? `saved rev ${res.id.slice(0, 8)}` : `deduped to ${res.id.slice(0, 8)}`;
              editorBaseId.value = res.id;
              editorDirty.value = false;
              onSave();
            } catch (e) {
              failNotice('configs.save-failed', e);
            }
          }}
        >
          {t('configs.save')}
        </button>
        <span class="muted" data-config-notice>
          {configNotice.value}
        </span>
      </div>
    </div>
  );
}

// SchemaControl renders one generated control. A newly-added schema property
// gets a control here with no hand-written change (VAL-CONFIG-006).
function SchemaControl({
  field,
  policy,
  onChange,
}: {
  field: SchemaField;
  policy: Record<string, unknown>;
  onChange: (p: Record<string, unknown>) => void;
}) {
  const val = policy[field.name];
  const set = (v: unknown) => onChange({ ...policy, [field.name]: v });

  if (field.control === 'array') {
    // Arrays (tools, locks) are edited via the Raw tab in v1; the form shows a
    // read-only summary so a newly-added array field still RENDERS as a control.
    const arr = Array.isArray(val) ? val : [];
    return (
      <label class="schema-field" data-field={field.name} data-control="array">
        <span class="field-label">{field.name}</span>
        <span class="field-array-summary">{t('configs.array-summary', { count: arr.length })}</span>
      </label>
    );
  }
  if (field.control === 'object') {
    return (
      <label class="schema-field" data-field={field.name} data-control="object">
        <span class="field-label">{field.name}</span>
        <span class="field-array-summary">{t('configs.object-summary')}</span>
      </label>
    );
  }
  return (
    <label class="schema-field" data-field={field.name} data-control={field.control}>
      <span class="field-label">
        {field.name}
        {field.required && <span class="req"> *</span>}
      </span>
      {field.control === 'checkbox' ? (
        <input
          type="checkbox"
          checked={val === true}
          onChange={(e) => set((e.target as HTMLInputElement).checked)}
        />
      ) : field.control === 'number' ? (
        <input
          type="number"
          value={typeof val === 'number' ? val : ''}
          onInput={(e) => set(Number((e.target as HTMLInputElement).value))}
        />
      ) : (
        <input
          type="text"
          value={typeof val === 'string' ? val : val == null ? '' : String(val)}
          onInput={(e) => set((e.target as HTMLInputElement).value)}
        />
      )}
    </label>
  );
}

// ---- DiffView (VAL-CONFIG-010..016) ------------------------------------------

function DiffView() {
  const pv = previewResult.value;
  const pending = previewPending.value;
  const errs = lintErrors.value;

  if (errs.length > 0) {
    // The lint gate blocked the preview — surface the error, no diff (VAL-CONFIG-008).
    return (
      <div class="diff-view diff-lint-error" data-testid="diff-view">
        <p class="warn" data-lint-error>
          {t('configs.lint-invalid')}
        </p>
        <ul>
          {errs.map((e, i) => (
            <li key={i} data-lint-item>
              <code>{e.path}</code>: {e.message}
            </li>
          ))}
        </ul>
      </div>
    );
  }

  if (!pv) {
    return (
      <div class="diff-view" data-testid="diff-view">
        <p class="muted">{pending ? t('configs.computing') : t('configs.edit-to-preview')}</p>
      </div>
    );
  }

  const rd = renderableDiff(pv.diff);
  const arc = aggregateArc(pv);

  return (
    <div class="diff-view" data-testid="diff-view" data-pending={pending ? '1' : '0'}>
      {/* Affected count — prominent, above the fold of the diff panel (VAL-CONFIG-014). */}
      <div class="preview-summary">
        <span class="affected" data-affected={pv.affected}>
          <strong>{pv.has_spend ? affectedCount(pv) : '—'}</strong> {t('configs.devices-affected')}
        </span>
        {/* Aggregate before→after arc — the RATIO, DiffView only, never the hero
            (RES-3b, VAL-CONFIG-016). */}
        {arc.show ? (
          <span class="agg-arc" data-aggregate={pv.fleet_delta.aggregate} title="fleet multiplier change">
            ×{fmtMult(arc.from)} <span class="arc">→</span> ×{fmtMult(arc.to)}
          </span>
        ) : (
          <span class="agg-arc agg-arc-empty" data-aggregate="none">
            × —
          </span>
        )}
      </div>

      {/* No-spend caveat — never a misleading zero (VAL-CONFIG-015). */}
      {!pv.has_spend && (
        <p class="caveat" data-caveat>
          {spendCaveat(pv)}
        </p>
      )}

      {/* Structured, grouped diff (VAL-CONFIG-010/011). */}
      <div class="policy-diff" data-testid="policy-diff">
        {rd.groups.length === 0 && <p class="muted">{t('configs.no-changes')}</p>}
        {rd.groups.map((g) => (
          <div key={g.kind + g.title} class="diff-group" data-group-kind={g.kind}>
            <h4>{g.title}</h4>
            <ul>
              {g.entries.map((e) => (
                <li key={e.id} class="diff-entry" data-op={e.op} data-entry-id={e.id}>
                  <span class="op-icon" style={{ color: e.hue }} aria-label={e.opLabel} title={e.opLabel}>
                    {e.icon}
                  </span>
                  <span class="op-label">{e.opLabel}</span>
                  <span class="entry-label">{e.label}</span>
                  {e.op === 'changed' && (
                    <span class="entry-change">
                      <code>{e.from}</code> → <code>{e.to}</code>
                    </span>
                  )}
                </li>
              ))}
            </ul>
          </div>
        ))}
      </div>

      {/* Per-dev DeltaPills — verbatim from FleetDeltaResult.PerDev (VAL-CONFIG-012). */}
      {pv.has_spend && pv.fleet_delta.per_dev.length > 0 && (
        <div class="delta-pills" data-testid="delta-pills">
          <h4>{t('configs.per-device-impact')}</h4>
          <ul>
            {pv.fleet_delta.per_dev.slice(0, 200).map((d) => (
              <li
                key={d.dev_id}
                class="delta-pill"
                data-dev={d.dev_id}
                data-current={d.current}
                data-desired={d.desired}
                data-ratio={d.ratio}
              >
                {deltaPillText(d)}
              </li>
            ))}
          </ul>
          {pv.fleet_delta.per_dev.length > 200 && (
            <p class="muted">{t('configs.and-more', { count: pv.fleet_delta.per_dev.length - 200 })}</p>
          )}
        </div>
      )}

      {/* The verbatim server formula — byte-identical, never paraphrased (VAL-CONFIG-013). */}
      <p class="formula" data-formula>
        {formulaText(pv.fleet_delta)}
      </p>
    </div>
  );
}

// ---- Assignment wizard (VAL-CONFIG-004/005) ----------------------------------

function AssignWizard({
  approvals,
  onChange,
  canWrite,
}: {
  approvals: Approval[];
  onChange: () => void;
  canWrite: boolean;
}) {
  const revs = configRevs.value;
  const [sel, setSel] = useState('');
  const [confirm, setConfirm] = useState<null | 'set' | 'clear'>(null);
  const canApprove = can('approve');
  const mySub = sessionState.value?.sub || '';

  async function doSetDefault() {
    const [cid, rev] = sel.split('|');
    try {
      const op = await setOrgDefault(cid, rev);
      configNotice.value = `set-default queued for four-eyes (approval ${op.approval_id})`;
      onChange();
    } catch (e) {
      failNotice('configs.setdefault-failed', e);
    }
  }

  async function doClearDefault() {
    try {
      const op = await clearOrgDefault();
      configNotice.value = `clear-default queued for four-eyes (approval ${op.approval_id})`;
      onChange();
    } catch (e) {
      failNotice('configs.cleardefault-failed', e);
    }
  }

  // Co-sign a pending four-eyes op. A distinct approver is required, so the
  // initiator's own control is disabled (A3 QW1) and a server 403 is surfaced —
  // matching deploy.tsx's FourEyesApproval pattern.
  async function coSign(id: string) {
    try {
      const resp = await approveApproval(id);
      if (resp.status === 403) configNotice.value = t('configs.self-approval');
      else if (!resp.ok) failNotice('configs.cosign-failed', resp.status);
      onChange();
    } catch (e) {
      failNotice('configs.cosign-failed', e);
    }
  }

  return (
    <div class="assign-wizard" data-testid="assign-wizard">
      <h3>{t('configs.assign-title')}</h3>
      <div class="assign-row">
        <select data-assign-select value={sel} onChange={(e) => setSel((e.target as HTMLSelectElement).value)}>
          <option value="">{t('configs.choose-rev')}</option>
          {revs.map((r) => (
            <option key={r.id} value={r.config_id + '|' + r.rev}>
              {r.name} · {r.rev.slice(0, 8)}
            </option>
          ))}
        </select>
        <button
          class="btn btn-primary"
          data-action="set-org-default"
          disabled={!canWrite || !sel}
          onClick={() => setConfirm('set')}
        >
          {t('configs.set-default')}
        </button>
        <button
          class="btn btn-danger"
          data-action="clear-org-default"
          disabled={!canWrite}
          onClick={() => setConfirm('clear')}
        >
          {t('configs.clear-default')}
        </button>
      </div>

      {canApprove && approvals.length > 0 && (
        <div class="approvals" data-testid="approvals">
          <h4>{t('configs.pending-approvals')}</h4>
          <ul>
            {approvals.map((a) => {
              const mine = a.approved_by === mySub;
              return (
                <li key={a.id} data-approval={a.id} data-approval-op={a.kind} data-requester={a.approved_by}>
                  <span>{a.kind}</span> {t('configs.initiated-by')} <code>{a.approved_by}</code>
                  <button
                    class="btn btn-quiet"
                    data-action="approve"
                    disabled={mine}
                    title={mine ? t('configs.self-approval') : t('configs.co-sign')}
                    onClick={() => void coSign(a.id)}
                  >
                    {t('configs.co-sign')}
                  </button>
                </li>
              );
            })}
          </ul>
        </div>
      )}

      {confirm === 'set' && (
        <ConfirmDialog
          title={t('configs.set-default-confirm-title')}
          message={t('configs.set-default-confirm-body')}
          confirmLabel={t('configs.set-default')}
          onConfirm={() => {
            setConfirm(null);
            void doSetDefault();
          }}
          onCancel={() => setConfirm(null)}
        />
      )}
      {confirm === 'clear' && (
        <ConfirmDialog
          title={t('configs.clear-default-confirm-title')}
          message={t('configs.clear-default-confirm-body')}
          confirmLabel={t('configs.clear-default')}
          danger
          onConfirm={() => {
            setConfirm(null);
            void doClearDefault();
          }}
          onCancel={() => setConfirm(null)}
        />
      )}
    </div>
  );
}

// structuredClonePolicy deep-copies a policy object so editing the form never
// mutates the cached list entry in place.
function structuredClonePolicy(p: Record<string, unknown>): Record<string, unknown> {
  return JSON.parse(JSON.stringify(p ?? {}));
}
