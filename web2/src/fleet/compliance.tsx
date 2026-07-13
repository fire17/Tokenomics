// Fleet compliance panel (board #20). GET /v1/fleet/compliance is a real,
// registered route (routes.go:276) but the handler is still a 501 stub
// (internal/server/measured.go handleFleetCompliance, lane W-MEASURED) — its
// own comment says the real source will be "rep.Reconcile" (Report.Compliance
// has no production writer, VAL-COMPLY-001). So the DTO below is NOT observed
// from a live response — see the comment on ComplianceRow for how it was
// reasoned and why it must be re-checked once the handler lands.
import { useEffect, useState } from 'preact/hooks';
import { Table, EmptyState, type Column } from '../ui/kit.js';
import { PanelBody } from '../ui/panelstate.js';
import { apiGetPanel, type PanelState } from '../api.js';
import { PreviewPill } from '../wired.js';
import { t } from '../i18n.js';

const COMPLIANCE_ROUTE = 'GET /v1/fleet/compliance';

// PROVISIONAL wire shape. Reasoned from two things actually on disk today:
//  - internal/server/measured.go's own comment: the handler will roll up from
//    rep.Reconcile (per-device reconcile briefs agents push), not from the
//    phantom Report.Compliance writer.
//  - the sibling shapes that already exist for a not-unlike verdict
//    (policy.RecOutcome: id/state/known/detected/compliant/pending_restart/err;
//    policy.ToolCompliance: id/desired/present/compliant/known) — both use a
//    plain id + boolean-ish verdict + optional string reason, snake_case JSON.
// A per-device roll-up is expected to carry AT LEAST a device id, a pass/fail-
// or-drift verdict, and a human reason. Every field below is OPTIONAL on
// purpose — the render must never invent a value for a field the real handler
// omits (absent renders "—", never a fabricated status). RE-CHECK THIS SHAPE
// AGAINST THE HANDLER THE MOMENT W-MEASURED LANDS.
interface ComplianceRow {
  dev_id?: string;
  /** Coarse verdict. Vocabulary is a guess — the real handler may use a
   *  different string set, or split "drift" out of "noncompliant" differently. */
  status?: 'compliant' | 'noncompliant' | 'drift' | string;
  /** Why — e.g. a missing-tool list or a policy violation detail. */
  detail?: string;
}

interface FleetComplianceDTO {
  devices?: ComplianceRow[];
}

const show = (v?: string) => (v ? v : '—');

function statusTone(status?: string): 'ok' | 'warn' | 'bad' {
  if (status === 'compliant') return 'ok';
  if (status === 'noncompliant') return 'bad';
  return 'warn'; // 'drift' and any unrecognized status both read as "needs attention"
}

export interface CompliancePanelProps {
  /** Scope the roll-up to ONE device (the drawer's). The route is fleet-wide, so
   *  without this the drawer would show the WHOLE fleet's findings under a single
   *  device's name — a table that reads as "this device" while listing everyone. */
  devId?: string;
}

export function CompliancePanel({ devId }: CompliancePanelProps = {}) {
  const [state, setState] = useState<PanelState<FleetComplianceDTO>>({ kind: 'loading' });
  const [nonce, setNonce] = useState(0);

  useEffect(() => {
    const ac = new AbortController();
    setState({ kind: 'loading' });
    apiGetPanel<FleetComplianceDTO>('/v1/fleet/compliance', ac.signal).then(setState).catch(() => {});
    return () => ac.abort();
  }, [nonce]);

  const retry = () => setNonce((n) => n + 1);

  return (
    <>
      <PreviewPill surface="fleet.compliance" />
      <PanelBody state={state} route={COMPLIANCE_ROUTE} onRetry={retry}>
      {(data) => {
        const all = data.devices ?? [];
        const rows = devId ? all.filter((r) => r.dev_id === devId) : all;
        if (rows.length === 0) {
          return (
            <EmptyState
              live
              tone="positive"
              icon="◎"
              title={t('fleet.compliance.emptyTitle')}
              body={t('fleet.compliance.emptyBody')}
            />
          );
        }
        const columns: Column<ComplianceRow>[] = [
          {
            id: 'dev', header: t('fleet.compliance.dev'),
            sortValue: (r) => r.dev_id ?? '',
            cell: (r) => <span class="mono">{show(r.dev_id)}</span>,
          },
          {
            id: 'status', header: t('fleet.compliance.status'),
            sortValue: (r) => r.status ?? '',
            cell: (r) => (r.status ? <span class={`pill tone-${statusTone(r.status)}`}>{r.status}</span> : <span>—</span>),
          },
          {
            id: 'detail', header: t('fleet.compliance.detail'),
            cell: (r) => show(r.detail),
          },
        ];
        return (
          <Table<ComplianceRow>
            columns={columns}
            rows={rows}
            rowKey={(r) => r.dev_id ?? String(rows.indexOf(r))}
            caption={t('fleet.compliance')}
            searchText={(r) => `${r.dev_id ?? ''} ${r.status ?? ''} ${r.detail ?? ''}`}
            filterPlaceholder={t('fleet.search')}
          />
        );
      }}
      </PanelBody>
    </>
  );
}
