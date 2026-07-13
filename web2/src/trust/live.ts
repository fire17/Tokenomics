// Trust hub — LIVE data layer. Approvals (GET /v1/approvals, CapApprove) and the
// hash-chained audit log (GET /v1/audit + /v1/audit/export, CapReadAudit) are real
// server surfaces rendered verbatim. Reads distinguish a 403 (caller lacks the
// capability), a transport error, an empty-but-genuine result, and data — never a
// fabricated or false-empty state (honesty creed). Mutations go through apiMutate
// (CSRF + Idempotency-Key). No client recompute of any figure.
import { apiMutate, apiMutatePanel, type PanelState } from '../api.js';

async function getJSON<T>(path: string, signal?: AbortSignal): Promise<{ ok: true; data: T } | { ok: false; status: number }> {
  let res: Response;
  try {
    res = await fetch(path, { credentials: 'same-origin', headers: { accept: 'application/json' }, signal });
  } catch (e) {
    if ((e as { name?: string }).name === 'AbortError') throw e;
    return { ok: false, status: 0 };
  }
  if (!res.ok) return { ok: false, status: res.status };
  return { ok: true, data: (await res.json()) as T };
}

// ---- approvals -------------------------------------------------------------

export interface Approval {
  id: string;
  kind: string;
  target?: string;
  approved_by: string;   // initiator's OIDC sub
  approved2_by?: string; // distinct co-signer
  state: string;         // pending|approved|rejected
  payload?: Record<string, string>;
  created_at: string;
  expires_at?: string;   // co-sign deadline; absent ⇒ no expiry
}

export type ApprovalsState =
  | { kind: 'loading' }
  | { kind: 'error'; status: number }
  | { kind: 'ok'; items: Approval[] };

export async function fetchApprovals(signal?: AbortSignal): Promise<ApprovalsState> {
  const r = await getJSON<{ approvals: Approval[] }>('/v1/approvals', signal);
  if (!r.ok) return { kind: 'error', status: r.status };
  return { kind: 'ok', items: r.data.approvals ?? [] };
}

export const approve = (id: string) => apiMutate<Approval>('POST', `/v1/approvals/${encodeURIComponent(id)}/approve`);
export const reject = (id: string) => apiMutate<Approval>('POST', `/v1/approvals/${encodeURIComponent(id)}/reject`);

/** Requester-cancel (withdraw a still-pending request). The handler is landing
 *  (W-ORG): a 501 is a FIRST-CLASS state, never a false success — apiMutatePanel
 *  surfaces it as { kind: 'pending', lane } so the caller can say so honestly. */
export const cancelApproval = (id: string): Promise<PanelState<Approval>> =>
  apiMutatePanel<Approval>('POST', `/v1/approvals/${encodeURIComponent(id)}/cancel`);

// ---- audit (hash-chained, tamper-evident) ----------------------------------

export const GENESIS = 'genesis';
export const AUDIT_EXPORT_URL = '/v1/audit/export'; // LIVE NDJSON download

export interface AuditEntry {
  seq: number;
  at: string;
  actor: string;
  role: string;
  action: string;
  target: string;
  detail?: Record<string, string>;
  prev_hash: string;
  entry_hash: string;
}

export type AuditState =
  | { kind: 'loading' }
  | { kind: 'error'; status: number }
  | { kind: 'ok'; entries: AuditEntry[]; count: number };

/** Newest-first page of the chain (server default order is chain-ascending; we
 *  request a bounded page and reverse for display). limit is 1..200 server-side. */
export async function fetchAudit(limit = 200, signal?: AbortSignal): Promise<AuditState> {
  const r = await getJSON<{ audit: AuditEntry[]; count: number }>(`/v1/audit?limit=${limit}`, signal);
  if (!r.ok) return { kind: 'error', status: r.status };
  return { kind: 'ok', entries: r.data.audit ?? [], count: r.data.count ?? (r.data.audit ?? []).length };
}

export interface VerifyResult { ok: boolean; broken_at: number; count: number; }

/** Server-side chain verification (?verify): re-walks prev_hash/entry_hash and
 *  reports the first broken seq (0 ⇒ intact) — the tamper-evident proof. Surfaces
 *  the failure status (403/500/…) so the caller can render an honest outcome
 *  instead of going silent on error. */
export async function verifyChain(signal?: AbortSignal): Promise<{ ok: true; data: VerifyResult } | { ok: false; status: number }> {
  return getJSON<VerifyResult>('/v1/audit?verify=1', signal);
}
