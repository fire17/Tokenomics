// Per-dev detail drill (VAL-FLEET-020/021/022/027/029/032). One inventory fetch
// (GET /v1/inventory/{dev}) + one roster fetch (GET /v1/devs/{id}/skills) back
// four panels:
//  - SystemHarnessPanel — system info + each harness's version + presence (021).
//  - UsageCostView — usage + DERIVED cost, honest "—" when absent, Intl money
//    formatting, no client-side pricing math (029/032).
//  - CompliancePanel — decodes the cr2 policy.CentralReport (020).
//  - SkillRoster — name+hash rows, content-open gated on skills.content (022/027).
// The full skill CONTENT viewer is the separate SkillView (/skills/{sha}, 023/024).
import { useEffect, useState } from 'preact/hooks';
import { getInventory, getDevSkills, getThread, postThreadMessage, revokeDev, revokeConsent } from '../api.js';
import type { ThreadMessage } from '../api.js';
import { can } from '../session.jsx';
import { RouteLink } from '../router.jsx';
import { LoadError } from '../components/loaderror.jsx';
import { ConfirmDialog } from '../components/confirmdialog.jsx';
import { t, fmtDate } from '../i18n.js';
import type { SkillRosterEntry } from '../api.gen.js';
import {
  decodeComplianceReport,
  decodeUsageBlock,
  formatMoney,
  formatTokens,
  recCompliant,
  type InventoryResponse,
  type InvHarness,
} from '../detail.types.js';
import { addCatalog } from '../i18n.js';
import { detailCatalog } from '../i18n/detail.js';

// This view's strings ride THIS chunk, not the first-paint catalog (board #15).
// Merged at module eval — before any component below renders.
addCatalog(detailCatalog);

export function DevDetailView({ devId }: { devId: string }) {
  const [inv, setInv] = useState<InventoryResponse | null>(null);
  const [skills, setSkills] = useState<SkillRosterEntry[] | null>(null);
  const [err, setErr] = useState('');
  const [skillsErr, setSkillsErr] = useState(false);

  function loadInv() {
    setErr('');
    setInv(null);
    getInventory(devId)
      .then(setInv)
      // A 404 means the device is enrolled but hasn't reported inventory yet —
      // an informational empty state, not a failure. Any other error is a real
      // load failure with a human message + Retry (never the raw "Error: … 404").
      .catch((e) => setErr(String(e).includes('404') ? '404' : 'error'));
  }
  // Skills roster: a fetch FAILURE is distinct from a consent-empty roster
  // (A4 R0-2 / A3) — surface a retry instead of a misleading "No skills
  // reported". The no-consent case is still handled by listGranted upstream.
  function loadSkills() {
    setSkillsErr(false);
    setSkills(null);
    getDevSkills(devId)
      .then(setSkills)
      .catch(() => setSkillsErr(true));
  }

  // Free-win admin actions (revamp B2): offboard the device (revoke certs +
  // purge relations) and force-revoke a consent scope. Both confirm first.
  const [confirm, setConfirm] = useState<{ kind: 'offboard' } | { kind: 'consent'; scope: string } | null>(null);
  const [actionNote, setActionNote] = useState<{ text: string; ok: boolean } | null>(null);

  async function doOffboard() {
    setActionNote(null);
    try {
      const resp = await revokeDev(devId);
      setActionNote(
        resp.ok
          ? { text: t('detail.offboard-done'), ok: true }
          : { text: t('detail.action-failed', { status: resp.status }), ok: false },
      );
      loadInv();
    } catch {
      setActionNote({ text: t('detail.action-failed-offline'), ok: false });
    }
  }
  async function doRevokeConsent(scope: string) {
    setActionNote(null);
    try {
      const resp = await revokeConsent(devId, scope);
      setActionNote(
        resp.ok
          ? { text: t('detail.consent-revoked', { scope }), ok: true }
          : { text: t('detail.action-failed', { status: resp.status }), ok: false },
      );
      loadInv();
    } catch {
      setActionNote({ text: t('detail.action-failed-offline'), ok: false });
    }
  }

  useEffect(() => {
    loadInv();
    loadSkills();
  }, [devId]);

  const scopes = inv?.scopes ?? [];
  const listGranted = scopes.includes('skills.list');
  const contentGranted = scopes.includes('skills.content');

  return (
    <div class="view-detail" data-dev-detail={devId}>
      <header class="detail-head">
        <h2>
          {t('detail.device')} <span class="mono">{devId}</span>
        </h2>
        <div class="detail-head-actions">
          {can('manage_admins') && (
            <button
              class="btn btn-quiet btn-danger"
              data-action="offboard-dev"
              title={t('detail.offboard-title')}
              onClick={() => setConfirm({ kind: 'offboard' })}
            >
              {t('detail.offboard')}
            </button>
          )}
          <RouteLink href="/">{t('detail.back-fleet')}</RouteLink>
        </div>
      </header>
      {actionNote && (
        <p class="detail-action-note" data-detail-action-note="1" role="status" aria-live="polite">
          <span class={'status-msg ' + (actionNote.ok ? 'status-msg-ok' : 'status-msg-bad')}>{actionNote.text}</span>
        </p>
      )}
      {err === '404' ? (
        <div class="empty-state" data-detail-no-inventory="1">
          <p class="empty-state-title">{t('detail.inventory-none')}</p>
          <p class="empty-state-hint">{t('detail.harness-empty')}</p>
        </div>
      ) : (
        err && <LoadError message={t('detail.inventory-error')} onRetry={loadInv} />
      )}
      {inv === null && !err && (
        <p class="muted" role="status" aria-live="polite">
          {t('detail.loading-device')}
        </p>
      )}
      {inv !== null && (
        <>
          <ScopeChips
            scopes={scopes}
            canRevoke={can('manage_consent')}
            onRevoke={(scope) => setConfirm({ kind: 'consent', scope })}
          />
          <SystemHarnessPanel inv={inv} />
          <UsageCostView inv={inv} usageGranted={scopes.includes('usage')} />
          <CompliancePanel inv={inv} />
          <SkillRoster
            devId={devId}
            skills={skills}
            skillsErr={skillsErr}
            onRetrySkills={loadSkills}
            listGranted={listGranted}
            contentGranted={contentGranted}
          />
        </>
      )}
      {can('message_dev') && <AdminChatPanel devId={devId} />}
      {confirm?.kind === 'offboard' && (
        <ConfirmDialog
          title={t('detail.offboard-confirm-title')}
          message={t('detail.offboard-confirm-body', { dev: devId })}
          confirmLabel={t('detail.offboard')}
          danger
          onConfirm={() => {
            setConfirm(null);
            void doOffboard();
          }}
          onCancel={() => setConfirm(null)}
        />
      )}
      {confirm?.kind === 'consent' && (
        <ConfirmDialog
          title={t('detail.consent-confirm-title')}
          message={t('detail.consent-confirm-body', { scope: confirm.scope, dev: devId })}
          confirmLabel={t('detail.consent-revoke')}
          danger
          onConfirm={() => {
            const scope = confirm.scope;
            setConfirm(null);
            void doRevokeConsent(scope);
          }}
          onCancel={() => setConfirm(null)}
        />
      )}
    </div>
  );
}

// ---- AdminChatPanel (§D admin→dev bi-directional secured chat) ------------------
//
// The console-side send/read half of the admin↔dev channel. It reads the
// "admin:<dev>" thread (GET /v1/threads/{id}) and sends into it (POST) so an admin
// can message a device from the console; the dev→admin direction already lands via
// the agent's mTLS outbox. The whole panel is gated on the caller's `message_dev`
// capability — the SAME capability the server enforces on the POST — so a Viewer or
// read-only Auditor never sees the send affordance (hiding here is UX; the server
// is the real gate). The capability gate lives at the caller's render site
// (`can('message_dev') && <AdminChatPanel/>`), so this component's hooks stay
// unconditional even if the principal's role flips mid-session (VAL-SPA-014). Chat
// is independent of inventory consent, so the panel renders regardless of the
// device's telemetry scopes.
function AdminChatPanel({ devId }: { devId: string }) {
  const threadId = 'admin:' + devId;
  const [messages, setMessages] = useState<ThreadMessage[] | null>(null);
  const [redacted, setRedacted] = useState(false);
  const [draft, setDraft] = useState('');
  const [sending, setSending] = useState(false);
  const [err, setErr] = useState('');
  const [loadErr, setLoadErr] = useState(false);

  async function load() {
    try {
      const thread = await getThread(threadId);
      setMessages(thread.messages);
      setRedacted(thread.body_redacted);
    } catch {
      setLoadErr(true);
    }
  }

  useEffect(() => {
    setMessages(null);
    setRedacted(false);
    setDraft('');
    setErr('');
    setLoadErr(false);
    void load();
  }, [devId]);

  async function onSend() {
    const body = draft.trim();
    if (!body || sending) return;
    setSending(true);
    setErr('');
    try {
      const resp = await postThreadMessage(threadId, body);
      if (resp.ok) {
        setDraft(''); // clears only on a confirmed 201
        await load();
      } else {
        setErr(t('detail.chat-send-failed'));
      }
    } catch {
      setErr(t('detail.chat-send-failed'));
    } finally {
      setSending(false);
    }
  }

  return (
    <section class="panel panel-chat" data-panel="admin-chat" aria-label="Message device">
      <h3>{t('detail.chat-title')}</h3>
      {err && (
        <p class="warn" data-chat-error role="alert">
          {err}
        </p>
      )}
      {loadErr ? (
        <LoadError
          message={t('detail.chat-load-failed')}
          onRetry={() => {
            setLoadErr(false);
            setMessages(null);
            void load();
          }}
        />
      ) : messages === null ? (
        <p class="muted" data-chat-loading role="status" aria-live="polite">
          {t('detail.chat-loading')}
        </p>
      ) : messages.length === 0 ? (
        <p class="muted chat-empty-invite" data-chat-empty>{t('detail.chat-empty')}</p>
      ) : (
        <ul class="chat-log" data-chat-log aria-live="polite" aria-label={t('detail.chat-title')}>
          {(messages ?? []).map((m) => (
            <li
              key={m.seq}
              class={'chat-msg' + (m.from === 'admin' ? ' chat-msg-admin' : ' chat-msg-dev')}
              data-chat-seq={m.seq}
              data-chat-from={m.from}
            >
              <span class="chat-meta">
                <span class="chat-from">{m.from}</span>
                <span class="chat-at muted">{fmtDate(m.at)}</span>
              </span>
              <span class="chat-body">{m.body ?? ''}</span>
            </li>
          ))}
        </ul>
      )}
      {redacted && <p class="muted" data-chat-redacted="1">{t('detail.chat-redacted')}</p>}
      <div class="chat-compose">
        <textarea
          class="chat-input"
          data-chat-input
          rows={2}
          aria-label={t('detail.chat-title')}
          placeholder={t('detail.chat-placeholder')}
          value={draft}
          disabled={sending}
          onInput={(e) => setDraft((e.target as HTMLTextAreaElement).value)}
        />
        <button
          class="btn btn-primary"
          data-action="send-chat"
          disabled={sending || draft.trim() === ''}
          onClick={() => void onSend()}
        >
          {sending ? t('detail.chat-sending') : t('detail.chat-send')}
        </button>
      </div>
    </section>
  );
}

function ScopeChips({
  scopes,
  canRevoke,
  onRevoke,
}: {
  scopes: string[];
  canRevoke: boolean;
  onRevoke: (scope: string) => void;
}) {
  return (
    <div class="scope-chips" data-panel="scopes" aria-label="Granted consent scopes">
      <span class="muted">{t('detail.consent')}</span>
      {scopes.length === 0 && <span class="muted">{t('detail.inventory-only')}</span>}
      {scopes.map((s) => (
        <span key={s} class="chip chip-scope" data-scope={s}>
          {s}
          {/* Admin forced opt-out (free-win): revoke this scope for the device. */}
          {canRevoke && (
            <button
              class="chip-revoke"
              data-action="revoke-consent"
              data-revoke-scope={s}
              title={t('detail.consent-revoke-title', { scope: s })}
              aria-label={t('detail.consent-revoke-title', { scope: s })}
              onClick={() => onRevoke(s)}
            >
              ✕
            </button>
          )}
        </span>
      ))}
    </div>
  );
}

// ---- SystemHarnessPanel (VAL-FLEET-021) ----------------------------------------

function SystemHarnessPanel({ inv }: { inv: InventoryResponse }) {
  // Prefer the structured `system` block; fall back to the flat allowlisted fields.
  const f = inv.fields || {};
  const sys = inv.system;
  const os = sys?.os || fieldStr(f, 'inventory.system.os');
  const arch = sys?.arch || fieldStr(f, 'inventory.system.arch');
  const agentVer = sys?.agent_ver || fieldStr(f, 'inventory.agent_ver');
  const cliVer = sys?.cli_ver || fieldStr(f, 'inventory.cli_ver');
  const toolVer = fieldStr(f, 'inventory.system.tool_version');
  const goVer = fieldStr(f, 'inventory.system.go_version');

  const harnesses: InvHarness[] =
    inv.harnesses && inv.harnesses.length > 0 ? inv.harnesses : flatHarness(f);

  return (
    <section class="panel panel-system" data-panel="system-harness" aria-label="System and harness inventory">
      <h3>{t('detail.system-harness')}</h3>
      <dl class="kv">
        <dt>{t('detail.os')}</dt>
        <dd data-sys="os">{os || '—'}</dd>
        <dt>{t('detail.arch')}</dt>
        <dd data-sys="arch">{arch || '—'}</dd>
        <dt>{t('detail.agent-version')}</dt>
        <dd data-sys="agent_ver">{agentVer || '—'}</dd>
        <dt>{t('detail.cli-version')}</dt>
        <dd data-sys="cli_ver">{cliVer || '—'}</dd>
        {toolVer && (
          <>
            <dt>{t('detail.tool-version')}</dt>
            <dd data-sys="tool_version">{toolVer}</dd>
          </>
        )}
        {goVer && (
          <>
            <dt>{t('detail.go-version')}</dt>
            <dd data-sys="go_version">{goVer}</dd>
          </>
        )}
      </dl>
      <h4>{t('detail.harnesses')}</h4>
      {harnesses.length === 0 ? (
        <p class="muted" data-harness-empty>{t('detail.harness-empty')}</p>
      ) : (
        <div class="table-scroll">
        <table class="harness-table">
          <thead>
            <tr>
              <th scope="col">{t('detail.th-harness')}</th>
              <th scope="col">{t('detail.th-version')}</th>
              <th scope="col">{t('detail.th-present')}</th>
              <th scope="col">{t('detail.th-auth')}</th>
              <th scope="col">{t('detail.th-plan')}</th>
            </tr>
          </thead>
          <tbody>
            {harnesses.map((h, i) => (
              <tr key={h.name + i} data-harness={h.name}>
                <td>{h.name || '—'}</td>
                <td data-harness-version>{h.version || '—'}</td>
                <td data-harness-present={h.present ? '1' : '0'}>{h.present ? t('detail.yes') : t('detail.no')}</td>
                <td>{h.auth_mode || '—'}</td>
                <td>{h.plan || '—'}</td>
              </tr>
            ))}
          </tbody>
        </table>
        </div>
      )}
    </section>
  );
}

// ---- UsageCostView (VAL-FLEET-029/032) -----------------------------------------

function UsageCostView({ inv, usageGranted }: { inv: InventoryResponse; usageGranted: boolean }) {
  const usage = decodeUsageBlock(inv.usage);
  return (
    <section class="panel panel-usage" data-panel="usage-cost" aria-label="Usage and cost">
      <h3>{t('detail.usage-cost')}</h3>
      {!usageGranted || usage === null ? (
        <p class="muted" data-usage-empty>
          {usageGranted ? t('detail.usage-none') : t('detail.usage-not-granted')}
        </p>
      ) : (
        <>
          <dl class="kv">
            <dt>{t('detail.total-tokens')}</dt>
            <dd data-usage-total-tokens>{formatTokens(usage.total_tokens)}</dd>
            <dt>{t('detail.cost')}</dt>
            {/* Honest "—" when the spine ships no cost (unpriced) — never a
                fabricated $0 (VAL-FLEET-029). Rendered via Intl (VAL-FLEET-032). */}
            <dd
              data-usage-cost={usage.cost ? String(usage.cost.amount) : 'absent'}
              data-usage-currency={usage.cost ? usage.cost.currency : ''}
            >
              {formatMoney(usage.cost)}
            </dd>
            <dt>{t('detail.as-of')}</dt>
            <dd data-usage-asof>{usage.as_of ? fmtDate(usage.as_of) : '—'}</dd>
          </dl>
          {usage.by_model.length > 0 && (
            <div class="table-scroll">
            <table class="usage-table">
              <thead>
                <tr>
                  <th scope="col">{t('detail.th-model')}</th>
                  <th scope="col">{t('detail.th-input')}</th>
                  <th scope="col">{t('detail.th-output')}</th>
                  <th scope="col">{t('detail.th-total')}</th>
                  <th scope="col">{t('detail.th-cost')}</th>
                </tr>
              </thead>
              <tbody>
                {usage.by_model.map((m) => (
                  <tr key={m.model} data-usage-model={m.model}>
                    <td>{m.model}</td>
                    <td>{formatTokens(m.input_tokens)}</td>
                    <td>{formatTokens(m.output_tokens)}</td>
                    <td>{formatTokens(m.total_tokens)}</td>
                    <td data-model-cost={m.cost ? String(m.cost.amount) : 'absent'}>
                      {formatMoney(m.cost)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            </div>
          )}
        </>
      )}
    </section>
  );
}

// ---- CompliancePanel (VAL-FLEET-020) -------------------------------------------

function CompliancePanel({ inv }: { inv: InventoryResponse }) {
  const report = decodeComplianceReport(inv.compliance_report);
  const codes = inv.compliance ?? [];
  const perRec = report?.reconcile?.per_rec ?? [];
  return (
    <section class="panel panel-compliance" data-panel="compliance" aria-label="Compliance">
      <h3>{t('detail.compliance')}</h3>
      {report && (
        <p class="muted" data-compliance-schema={report.schema_version}>
          {t('detail.schema')} {report.schema_version || '—'}
          {report.reconcile && (
            <span data-compliance-converged={report.reconcile.converged ? '1' : '0'}>
              {' · '}
              {report.reconcile.converged ? t('detail.converged') : t('detail.not-converged')}
            </span>
          )}
        </p>
      )}
      {perRec.length > 0 ? (
        <div class="table-scroll">
        <table class="compliance-table">
          <thead>
            <tr>
              <th scope="col">{t('detail.th-recommendation')}</th>
              <th scope="col">{t('detail.th-state')}</th>
              <th scope="col">{t('detail.th-detected')}</th>
              <th scope="col">{t('detail.th-compliant')}</th>
            </tr>
          </thead>
          <tbody>
            {perRec.map((r) => (
              <tr
                key={r.id}
                data-rec-id={r.id}
                data-rec-state={r.state}
                data-rec-detected={r.detected ? '1' : '0'}
                data-rec-compliant={recCompliant(r) ? '1' : '0'}
                class={recCompliant(r) ? 'rec-ok' : 'rec-bad'}
              >
                <td>
                  {r.id}
                  {r.pending_restart && <span class="muted"> {t('detail.pending-restart')}</span>}
                </td>
                <td>{r.state || '—'}</td>
                <td>{r.detected ? t('detail.yes') : t('detail.no')}</td>
                <td>{recCompliant(r) ? '✓' : '✗'}</td>
              </tr>
            ))}
          </tbody>
        </table>
        </div>
      ) : (
        <p class="muted" data-compliance-empty>{t('detail.compliance-empty')}</p>
      )}
      {codes.length > 0 && (
        <div class="compliance-codes" data-compliance-codes>
          <h4>{t('detail.observed')}</h4>
          <ul>
            {codes.map((c) => (
              <li key={c} data-code={c}>
                {c}
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  );
}

// ---- SkillRoster (VAL-FLEET-022/027) -------------------------------------------

function SkillRoster({
  devId,
  skills,
  skillsErr,
  onRetrySkills,
  listGranted,
  contentGranted,
}: {
  devId: string;
  skills: SkillRosterEntry[] | null;
  skillsErr: boolean;
  onRetrySkills: () => void;
  listGranted: boolean;
  contentGranted: boolean;
}) {
  return (
    <section class="panel panel-skills" data-panel="skills" aria-label="Skills roster">
      <h3>
        {t('detail.skills')}
        {!contentGranted && listGranted && (
          <span class="muted" data-content-gated="1">
            {' '}
            {t('detail.content-not-granted')}
          </span>
        )}
      </h3>
      {!listGranted ? (
        <p class="muted" data-skills-list-gated="1">{t('detail.skills-list-gated')}</p>
      ) : skillsErr ? (
        <LoadError onRetry={onRetrySkills} />
      ) : skills === null ? (
        <p class="muted" role="status" aria-live="polite">{t('detail.loading-skills')}</p>
      ) : skills.length === 0 ? (
        <p class="muted">{t('detail.no-skills')}</p>
      ) : (
        <div class="table-scroll">
        <table class="skills-table">
          <thead>
            <tr>
              <th scope="col">{t('detail.th-name')}</th>
              <th scope="col">{t('detail.th-harness')}</th>
              <th scope="col">{t('detail.th-hash')}</th>
              <th scope="col">{t('detail.th-content')}</th>
            </tr>
          </thead>
          <tbody>
            {skills.map((s) => (
              <tr key={s.sha256} data-skill-sha={s.sha256}>
                <td>{s.name}</td>
                <td>{s.harness}</td>
                <td class="mono muted">{s.sha256.slice(0, 12)}…</td>
                <td>
                  {contentGranted ? (
                    <RouteLink href={'/skills/' + s.sha256 + '?name=' + encodeURIComponent(s.name)}>
                      {t('detail.view')}
                    </RouteLink>
                  ) : (
                    <button
                      class="btn btn-quiet"
                      disabled
                      data-content-open-disabled="1"
                      title="content scope not granted"
                    >
                      {t('detail.view')}
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        </div>
      )}
    </section>
  );
}

// ---- helpers -------------------------------------------------------------------

function fieldStr(fields: Record<string, unknown>, key: string): string {
  const v = fields[key];
  return typeof v === 'string' ? v : v === undefined || v === null ? '' : String(v);
}

// flatHarness reconstructs a single harness row from the flat allowlisted fields
// when the structured `harnesses` block is absent (older inventory shape).
function flatHarness(fields: Record<string, unknown>): InvHarness[] {
  const name = fieldStr(fields, 'inventory.harnesses.name');
  if (!name) return [];
  return [
    {
      name,
      present: fields['inventory.harnesses.present'] === true,
      version: fieldStr(fields, 'inventory.harnesses.version'),
      auth_mode: fieldStr(fields, 'inventory.harnesses.auth_mode') || undefined,
      plan: fieldStr(fields, 'inventory.harnesses.plan') || undefined,
    },
  ];
}
