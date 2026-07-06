// Typed API client for the config editor surface, over the spine /v1 routes.
// Reuses web/src/api.ts's apiFetch (credentials + CSRF/Idempotency on mutations,
// offline accounting). Reads carry no CSRF; preview is a compute-only POST that
// still carries the CSRF/idempotency headers like any mutation (harmless — it is
// idempotent server-side).

import { apiFetch } from '../api.js';
import type { ConfigListResponse, JSONSchema, PreviewResponse } from './model.js';

/** getConfigs lists the named config revs + the org-default marker
 * (VAL-CONFIG-001). */
export async function getConfigs(): Promise<ConfigListResponse> {
  const resp = await apiFetch('/configs');
  if (!resp.ok) throw new Error('configs: ' + resp.status);
  return (await resp.json()) as ConfigListResponse;
}

export interface SaveConfigResult {
  id: string;
  config_id: string;
  rev: string;
  created: boolean; // false ⇒ dedupe hit (VAL-CONFIG-002)
}

/** saveConfig POSTs a policy as a content-addressed rev; a byte-identical policy
 * dedupes to the same id (VAL-CONFIG-002). */
export async function saveConfig(name: string, policy: Record<string, unknown>): Promise<SaveConfigResult> {
  const resp = await apiFetch('/configs', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name, policy }),
  });
  if (resp.status !== 200 && resp.status !== 201) throw new Error('save config: ' + resp.status);
  const body = (await resp.json()) as SaveConfigResult;
  return { ...body, created: resp.status === 201 };
}

/** deleteConfig removes a content-addressed rev by id → 204 (VAL-CONFIG-003). */
export async function deleteConfig(id: string): Promise<void> {
  const resp = await apiFetch('/configs/' + encodeURIComponent(id), { method: 'DELETE' });
  if (resp.status !== 204) throw new Error('delete config: ' + resp.status);
}

/** previewConfig posts the edited candidate policy for the server-authored diff +
 * fleet delta (VAL-CONFIG-009..016). id is the base config rev being edited, or
 * "new" for a fresh draft. The AbortSignal wires the single-flight cancel. */
export async function previewConfig(
  id: string,
  policy: Record<string, unknown>,
  signal: AbortSignal,
): Promise<PreviewResponse> {
  const resp = await apiFetch('/configs/' + encodeURIComponent(id || 'new') + '/preview', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ policy }),
    signal,
  });
  if (!resp.ok) throw new Error('preview: ' + resp.status);
  return (await resp.json()) as PreviewResponse;
}

export interface PendingOp {
  approval_id: string;
  op: string;
  pending: boolean;
}

/** setOrgDefault requests promotion of (configId, rev) to the org default. This is
 * a fleet-wide change, so the spine returns a PENDING four-eyes approval (202);
 * it does not take effect until a DISTINCT approver co-signs (VAL-CONFIG-004,
 * RES-24). */
export async function setOrgDefault(configId: string, rev: string): Promise<PendingOp> {
  const resp = await apiFetch('/configs/' + encodeURIComponent(configId) + '/default', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ rev }),
  });
  if (resp.status !== 202) throw new Error('set default: ' + resp.status);
  return (await resp.json()) as PendingOp;
}

/** clearOrgDefault clears the org default via the SINGLETON path
 * DELETE /v1/configs/default — never the rev-scoped shape (VAL-CONFIG-005,
 * RES-24). Also four-eyes-gated (202 pending). */
export async function clearOrgDefault(): Promise<PendingOp> {
  const resp = await apiFetch('/configs/default', { method: 'DELETE' });
  if (resp.status !== 202) throw new Error('clear default: ' + resp.status);
  return (await resp.json()) as PendingOp;
}

export interface Approval {
  id: string;
  kind: string;
  target?: string;
  approved_by: string;
  approved2_by?: string;
  state: string;
  payload?: Record<string, string>;
}

/** getApprovals lists the pending four-eyes queue (approver capability). */
export async function getApprovals(): Promise<Approval[]> {
  const resp = await apiFetch('/approvals');
  if (!resp.ok) throw new Error('approvals: ' + resp.status);
  const body = await resp.json();
  return (body.approvals || []) as Approval[];
}

/** approveApproval co-signs a pending op; a distinct approver (≠ initiator)
 * applies it (VAL-CONFIG-004). */
export async function approveApproval(id: string): Promise<Response> {
  return apiFetch('/approvals/' + encodeURIComponent(id) + '/approve', { method: 'POST' });
}

/** rejectApproval declines a pending four-eyes op — the initiator's request
 * does not take effect (POST /v1/approvals/{id}/reject). */
export async function rejectApproval(id: string): Promise<Response> {
  return apiFetch('/approvals/' + encodeURIComponent(id) + '/reject', { method: 'POST' });
}

/** getPolicySchema fetches the openapi `Policy` JSON-schema that drives the
 * SchemaForm and the client lint (VAL-CONFIG-006/008, RES-22). */
export async function getPolicySchema(): Promise<JSONSchema | undefined> {
  const resp = await apiFetch('/openapi.json');
  if (!resp.ok) throw new Error('openapi: ' + resp.status);
  const doc = await resp.json();
  return doc?.components?.schemas?.Policy as JSONSchema | undefined;
}
