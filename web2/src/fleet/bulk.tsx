// Fleet bulk actions (board #20, P0-3) — the most dangerous panel in the registry.
//
// WHAT WAS HERE BEFORE: two buttons labelled "Deploy to selected" and "Revoke
// selected" whose onClick was `setSelected(new Set())`. They CLEARED THE SELECTION.
// No POST, no mutation, no error — the selection vanished and an operator had every
// reason to believe a fleet mutation had fired. That is not a missing feature; it is
// a control that lies about acting.
//
// WHAT IT IS NOW:
//  1. Both buttons hit the REAL routes (POST /v1/fleet/bulk/{deploy,revoke}) with an
//     explicit dev_id[] — never a wildcard.
//  2. Both are CONFIRM-GATED (arm → confirm), like every other consequential control.
//  3. The handlers are still landing (501, lane W-FLEET-SCOPE). A 501 is reported as
//     what it is — "the request was NOT applied" — and never dressed up as success.
//  4. SECURITY HOLD (VAL-ROLL-010): selecting the ENTIRE addressable roster is a
//     fleet-wide effect, and internal/server/rollout.go:158 still tests the LITERAL
//     selector "*" instead of routing through fleetWideEffect(resolveMembers(...)).
//     Until that chokepoint lands, a full-roster selection could reach every device
//     behind a SINGLE approver without anyone typing "*". So the control DISABLES
//     itself there, with the reason stated on screen — it does not silently proceed,
//     and it does not silently do nothing.
import { useState } from 'preact/hooks';
import { apiMutatePanel, type PanelState } from '../api.js';
import { PreviewPill } from '../wired.js';
import { t, fmtNumber } from '../i18n.js';

/** Per-device outcome: a bulk action over N devices partially succeeds — that is the
 *  NORMAL case, not an edge case, so the result is a list, never one boolean. */
export interface BulkOutcome {
  dev_id: string;
  ok: boolean;
  error?: string;
}
export interface BulkResult {
  outcomes?: BulkOutcome[];
}

type Action = 'deploy' | 'revoke';

export interface BulkActionsProps {
  selected: Set<string>;
  /** Size of the ADDRESSABLE roster — selecting all of it is a fleet-wide effect. */
  rosterSize: number;
  /** Called after a real, applied mutation so the caller can refetch + clear. */
  onApplied: () => void;
}

export function BulkActions({ selected, rosterSize, onApplied }: BulkActionsProps) {
  const [armed, setArmed] = useState<Action | null>(null);
  const [state, setState] = useState<PanelState<BulkResult> | null>(null);

  const ids = [...selected];
  // The security gate. NOT a UI nicety: a selection that resolves to every device has
  // fleet-wide effect and must park behind a DISTINCT second approver — which the
  // server cannot yet enforce for a non-literal target (see the header).
  const fleetWide = rosterSize > 0 && ids.length >= rosterSize;

  async function run(action: Action) {
    setArmed(null);
    setState({ kind: 'loading' });
    const res = await apiMutatePanel<BulkResult>('POST', `/v1/fleet/bulk/${action}`, { dev_ids: ids });
    setState(res);
    if (res.kind === 'ready') onApplied(); // ONLY a real 2xx clears the selection
  }

  return (
    <span class="bulk-actions">
      <PreviewPill surface="fleet.bulk" />
      <span class="bulk-count readout">{t('fleet.bulk.selected', { n: fmtNumber(ids.length) })}</span>

      {fleetWide ? (
        // Disabled WITH THE REASON. A control the system cannot safely honour must say
        // so — not grey out mutely, and certainly not pretend to fire.
        <span class="bulk-blocked" role="note">
          <button type="button" class="btn-quiet" disabled aria-disabled="true">{t('fleet.bulk.deploy')}</button>
          <button type="button" class="btn-quiet" disabled aria-disabled="true">{t('fleet.bulk.revoke')}</button>
          <span class="bulk-blocked-why">{t('fleet.bulk.fleetWideBlocked')}</span>
        </span>
      ) : armed ? (
        <span class="bulk-confirm">
          <button type="button" class="btn-danger" onClick={() => run(armed)}>
            {t(armed === 'deploy' ? 'fleet.bulk.confirmDeploy' : 'fleet.bulk.confirmRevoke', { n: fmtNumber(ids.length) })}
          </button>
          <button type="button" class="btn-quiet" onClick={() => setArmed(null)}>{t('fleet.bulk.cancel')}</button>
        </span>
      ) : (
        <>
          <button type="button" class="btn-quiet" disabled={ids.length === 0} onClick={() => setArmed('deploy')}>
            {t('fleet.bulk.deploy')}
          </button>
          <button type="button" class="btn-quiet" disabled={ids.length === 0} onClick={() => setArmed('revoke')}>
            {t('fleet.bulk.revoke')}
          </button>
        </>
      )}

      {state && <BulkResultLine state={state} count={ids.length} />}
    </span>
  );
}

/** The outcome, stated exactly. A 501 says the request was NOT applied — the one thing
 *  a bulk control must never leave ambiguous. */
function BulkResultLine({ state, count }: { state: PanelState<BulkResult>; count: number }) {
  if (state.kind === 'loading') return <span class="bulk-result muted" role="status">{t('panel.loading')}</span>;
  if (state.kind === 'pending') {
    return (
      <span class="bulk-result" role="status">
        <b>{t('fleet.bulk.pending', { lane: state.lane || t('panel.pending.lane') })}</b>{' '}
        {t('fleet.bulk.pendingNoop', { n: fmtNumber(count) })}
      </span>
    );
  }
  if (state.kind === 'error') {
    return <span class="bulk-result bulk-bad" role="alert">{t('fleet.bulk.failed', { status: state.status || '—' })}</span>;
  }
  const outcomes = state.data?.outcomes ?? [];
  const ok = outcomes.filter((o) => o.ok).length;
  const failed = outcomes.filter((o) => !o.ok);
  return (
    <span class="bulk-result" role="status">
      <b>{t('fleet.bulk.result', { ok: fmtNumber(ok), fail: fmtNumber(failed.length) })}</b>
      {failed.length > 0 && (
        <ul class="bulk-failed">
          {failed.map((o) => (
            <li key={o.dev_id}><span class="mono">{o.dev_id}</span> — {o.error || t('fleet.bulk.failedDev')}</li>
          ))}
        </ul>
      )}
    </span>
  );
}
