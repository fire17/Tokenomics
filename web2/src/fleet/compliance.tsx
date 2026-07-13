// Fleet compliance panel — LIVE against GET /v1/fleet/compliance (the handler landed
// in commit 09f5f3b: internal/server/measured.go handleFleetCompliance). The DTO below
// is now READ OFF THE HANDLER, not reasoned ahead of it: the roll-up comes from
// rep.Reconcile (Report.Compliance has no production writer, VAL-COMPLY-001) and
// synthetic reports are excluded from the source rows.
//
// The two things this panel exists to not get wrong:
//
//   - "unknown" IS A STATUS. A device that never reported a reconcile brief is neither
//     compliant nor non-compliant — the server says "unknown", and SILENCE IS NOT
//     COMPLIANCE. It renders as needs-attention, never as a green row.
//   - devs_unreported IS SHOWN. A table that quietly omits the devices it knows nothing
//     about reads as a full audit when it is a partial one. On a fresh fleet EVERY row
//     is unknown — the footer says so out loud rather than letting a screen full of
//     grey pills pass for coverage.
import { useEffect, useState } from 'preact/hooks';
import { Table, EmptyState, type Column } from '../ui/kit.js';
import { PanelBody } from '../ui/panelstate.js';
import { apiGetPanel, type PanelState } from '../api.js';
import { PreviewPill } from '../wired.js';
import { t, fmtNumber } from '../i18n.js';

const COMPLIANCE_ROUTE = 'GET /v1/fleet/compliance';

/** One device's verdict, verbatim from the handler (measured.go:268-305).
 *  status ∈ compliant | noncompliant | drift | unknown — an unrecognized value from a
 *  newer server renders raw and tones as needs-attention (forward-tolerant, never
 *  silently promoted to "compliant"). */
interface ComplianceRow {
  dev_id?: string;
  status?: string;
  /** The server's reason: a violation KIND (details stay on the device view), the recs
   *  still pending, or "no reconcile brief reported yet". */
  detail?: string;
}

/** The response's own honesty ledger (measured.go:308-314). */
interface FleetComplianceDTO {
  devices?: ComplianceRow[];
  devs_total?: number;
  /** Devices with no reconcile brief at all — the size of what this audit CANNOT see. */
  devs_unreported?: number;
  source_of_truth?: string;
  synthetic_excluded?: boolean;
}

const show = (v?: string) => (v ? v : '—');

/** compliant is the ONLY green. Everything else — noncompliant, drift, unknown, and any
 *  status this build has never heard of — reads as needs-attention. An unknown device is
 *  a device nobody has heard from; tone it as reassurance and the panel starts lying. */
function statusTone(status?: string): 'ok' | 'warn' | 'bad' {
  if (status === 'compliant') return 'ok';
  if (status === 'noncompliant') return 'bad';
  return 'warn';
}

const KNOWN_STATUS = new Set(['compliant', 'noncompliant', 'drift', 'unknown']);

/** Localized label for a known status; a future server's new status renders as the
 *  server's own word rather than a key or a guess. */
function statusLabel(status: string): string {
  return KNOWN_STATUS.has(status) ? t(`fleet.compliance.st.${status}`) : status;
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
        const unreported = data.devs_unreported ?? 0;
        const total = data.devs_total ?? all.length;

        // The audit's own coverage, fleet-wide. Never rendered in the per-device drawer
        // (a fleet count under one device's name reads as that device's problem), and
        // never over an EMPTY fleet: "all 0 devices have filed a reconcile brief" is a
        // vacuous truth that reads as reassurance. No devices, no coverage claim.
        const footer =
          devId || total === 0 ? null : (
            <p class="muted compliance-coverage">
              {unreported > 0
                ? t('fleet.compliance.unreported', { n: fmtNumber(unreported), total: fmtNumber(total) })
                : t('fleet.compliance.allReported', { total: fmtNumber(total) })}
              {data.source_of_truth ? ` · ${t('fleet.compliance.source', { src: data.source_of_truth })}` : ''}
              {data.synthetic_excluded ? ` · ${t('fleet.compliance.synthetic')}` : ''}
            </p>
          );

        if (rows.length === 0) {
          // NOT an all-clear. Zero rows means the roll-up returned nothing for this scope
          // — an empty fleet, or a device the fleet-wide response does not carry. Neither
          // is evidence of compliance, so this state is neutral, never green.
          return (
            <>
              <EmptyState
                live
                icon="◌"
                title={t('fleet.compliance.emptyTitle')}
                body={devId ? t('fleet.compliance.emptyBodyDev') : t('fleet.compliance.emptyBody')}
              />
              {footer}
            </>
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
            cell: (r) =>
              r.status ? (
                <span class={`pill tone-${statusTone(r.status)}`}>{statusLabel(r.status)}</span>
              ) : (
                <span>—</span>
              ),
          },
          {
            id: 'detail', header: t('fleet.compliance.detail'),
            cell: (r) => show(r.detail),
          },
        ];
        return (
          <>
            <Table<ComplianceRow>
              columns={columns}
              rows={rows}
              rowKey={(r) => r.dev_id ?? String(rows.indexOf(r))}
              caption={t('fleet.compliance')}
              searchText={(r) => `${r.dev_id ?? ''} ${r.status ?? ''} ${r.detail ?? ''}`}
              filterPlaceholder={t('fleet.search')}
            />
            {footer}
          </>
        );
      }}
      </PanelBody>
    </>
  );
}
