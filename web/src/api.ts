// Hand-written typed API client over the spine's /v1 surface.
//
// Contract-relevant behavior:
//  - Every MUTATION carries the double-submit CSRF token from /v1/me as
//    X-CSRF-Token plus an Idempotency-Key ULID; GET reads and the SSE stream
//    carry neither (SPA-016, VAL-SPA-015 shape).
//  - Any network-level failure flips the app into offline mode; a successful
//    response flips it back (SPA-018/019).
//  - /v1/healthz is called ONLY from the focus/visibilitychange hook in
//    app.tsx — nothing in this module polls on a timer (SPA-027).
import { csrfToken, refreshSession } from './session.jsx';
import { markOffline, markOnline } from './store.jsx';
import type {
  Admin,
  Approval,
  Assignment,
  AuditEntry,
  ConfigRev,
  DeployRecord,
  DevState,
  EnrollTokenMint,
  FleetPage,
  SkillRosterEntry,
  SuggestionView,
} from './api.gen.js';
import type { InventoryResponse, PendingToken } from './detail.types.js';

const MUTATING = ['POST', 'PUT', 'DELETE', 'PATCH'];

/** apiFetch wraps fetch with credentials, offline accounting, and the
 * CSRF/idempotency headers on mutations. */
export async function apiFetch(path: string, options: RequestInit = {}): Promise<Response> {
  const headers = new Headers(options.headers);
  headers.set('Accept', 'application/json');
  const method = (options.method || 'GET').toUpperCase();
  if (MUTATING.includes(method)) {
    headers.set('X-CSRF-Token', csrfToken);
    if (!headers.has('Idempotency-Key')) {
      headers.set('Idempotency-Key', ulid());
    }
  }
  let resp: Response;
  try {
    resp = await fetch('/v1' + path, { ...options, credentials: 'include', headers });
  } catch (e) {
    // Network-level failure = server unreachable (offline is a NORMAL state).
    markOffline();
    throw e;
  }
  markOnline();
  if (resp.status === 403) {
    // Mid-session 403 = the principal's role/capabilities may have changed
    // server-side; refresh them from /v1/me (coalesced + debounced) so the UI
    // reflects the new role before a view shows its forbidden state (VAL-SPA-014).
    // Fire-and-forget: the caller still receives THIS 403 to render its inline error.
    void refreshSession();
  }
  return resp;
}

// ---- fleet ------------------------------------------------------------------

export interface FleetResult {
  notModified: boolean;
  page?: FleetPage;
  etag: string;
}

// FLEET_PAGE_LIMIT keeps the cold load cheap: the first page requests at most
// 100 tiles — paged, never all devs at once (VAL-FLEET-003).
export const FLEET_PAGE_LIMIT = 100;

/** getFleet fetches one fleet page, honoring a cached ETag (304 → notModified). */
export async function getFleet(etag?: string, cursor?: string, limit = FLEET_PAGE_LIMIT): Promise<FleetResult> {
  const params = new URLSearchParams();
  params.set('limit', String(limit));
  if (cursor) params.set('cursor', cursor);
  const qs = params.toString();
  const headers: Record<string, string> = {};
  if (etag) headers['If-None-Match'] = etag;
  const resp = await apiFetch('/fleet' + (qs ? '?' + qs : ''), { headers });
  if (resp.status === 304) {
    return { notModified: true, etag: etag || '' };
  }
  if (!resp.ok) throw new Error('fleet: ' + resp.status);
  const page = (await resp.json()) as FleetPage;
  return { notModified: false, page, etag: resp.headers.get('ETag') || page.etag || '' };
}

// ---- usage / economics (GET /v1/fleet/usage) ----------------------------------

/** MoneyAmount is a server-DERIVED cost figure (never sent by an agent). */
export interface MoneyAmount {
  amount: number;
  currency: string;
}

export interface ModelUsage {
  model: string;
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
  cost: MoneyAmount;
}

// UsageWindow is the reported span a fleet roll-up covers (VAL-FLEET-030).
export interface UsageWindow {
  from: string;
  to: string;
}

// TopConsumer is one top token-consuming device in the fleet roll-up
// (VAL-FLEET-030); per-dev, so ABSENT for a read-only auditor. cost is derived
// and omitted when unpriced.
export interface TopConsumer {
  dev_id: string;
  name: string;
  total_tokens: number;
  cost?: MoneyAmount;
}

// UsageReport mirrors internal/server/usage.go usageReport. Cost is DERIVED
// server-side from consented usage tokens (PRIV-001) — the client never does
// cost math; it renders these figures verbatim. window/top_consumers back the
// pre-aggregated fleet dashboard (VAL-FLEET-030).
export interface UsageReport {
  total_tokens: number;
  cost: MoneyAmount;
  by_model: ModelUsage[];
  window?: UsageWindow;
  top_consumers?: TopConsumer[];
}

/** getFleetUsage fetches the server-derived fleet economics (tokens + cost) in
 * ONE pre-aggregated response — the SPA never fetches all devs to build the
 * roll-up (VAL-FLEET-030). A device without `usage` consent contributes nothing;
 * the figure is derived, not collected. */
export async function getFleetUsage(): Promise<UsageReport> {
  const resp = await apiFetch('/fleet/usage');
  if (!resp.ok) throw new Error('fleet usage: ' + resp.status);
  return (await resp.json()) as UsageReport;
}

// ---- version drift histogram (GET /v1/fleet/versions) -------------------------

/** VersionBucket is one row of the pre-aggregated version-drift histogram. */
export interface VersionBucket {
  agent_ver: string;
  cli_ver: string;
  count: number;
}

/** FleetVersions is the server pre-aggregated version inventory (VAL-SRV-011);
 * bucket counts sum to total. The SPA renders it WITHOUT re-deriving from devs. */
export interface FleetVersions {
  buckets: VersionBucket[];
  total: number;
  etag: string;
}

/** getFleetVersions fetches the version-drift histogram in ONE pre-aggregated
 * call — the SPA never fetches all devs to build it (§B versions histogram). */
export async function getFleetVersions(): Promise<FleetVersions> {
  const resp = await apiFetch('/fleet/versions');
  if (!resp.ok) throw new Error('fleet versions: ' + resp.status);
  return (await resp.json()) as FleetVersions;
}

// ---- per-dev inventory (drill) ------------------------------------------------

/** getInventory fetches one device's inventory drill payload — system/harness
 * fields, granted `scopes` (drives content-view gating, VAL-FLEET-027), the cr2
 * compliance report (VAL-FLEET-020), and the usage+cost block (VAL-FLEET-029).
 * It is bounded server-side to wire.ReportFields + the device's consent. */
export async function getInventory(devId: string): Promise<InventoryResponse> {
  const resp = await apiFetch('/inventory/' + encodeURIComponent(devId));
  if (!resp.ok) throw new Error('inventory: ' + resp.status);
  return (await resp.json()) as InventoryResponse;
}

// ---- enrollment tokens (onboarding management, VAL-FLEET-017/018) --------------

/** getPendingTokens lists the unused/unrevoked/unexpired enrollment tokens (never
 * a plaintext value) for the onboarding surface (VAL-FLEET-017). */
export async function getPendingTokens(): Promise<PendingToken[]> {
  const resp = await apiFetch('/enroll/pending');
  if (!resp.ok) throw new Error('pending tokens: ' + resp.status);
  const body = await resp.json();
  return (body.pending || []) as PendingToken[];
}

/** revokeEnrollToken revokes an unused enrollment token by id (VAL-FLEET-018).
 * A 204 means the token can no longer enroll a device. */
export async function revokeEnrollToken(id: string): Promise<Response> {
  return apiFetch('/enroll/token/' + encodeURIComponent(id), { method: 'DELETE' });
}

// ---- audit ------------------------------------------------------------------

export interface AuditPage {
  audit: AuditEntry[];
  count: number;
  next_cursor?: number;
}

/** getAuditPage fetches one cursor page of the hash-chained audit log
 * (newest first; advance with next_cursor — SPA-028). */
export async function getAuditPage(cursor?: number, limit = 25): Promise<AuditPage> {
  const params = new URLSearchParams();
  params.set('limit', String(limit));
  if (cursor) params.set('cursor', String(cursor));
  const resp = await apiFetch('/audit?' + params.toString());
  if (!resp.ok) throw new Error('audit: ' + resp.status);
  return (await resp.json()) as AuditPage;
}

/** verifyAuditChain runs the server-side tamper-detection pass. */
export async function verifyAuditChain(): Promise<{ ok: boolean; broken_at: number; count: number }> {
  const resp = await apiFetch('/audit?verify=1');
  if (!resp.ok) throw new Error('audit verify: ' + resp.status);
  return resp.json();
}

// ---- skills (CAS) -------------------------------------------------------------

/** getDevSkills fetches a device's skill roster (names + content hashes). */
export async function getDevSkills(devId: string): Promise<SkillRosterEntry[]> {
  const resp = await apiFetch('/devs/' + encodeURIComponent(devId) + '/skills');
  if (!resp.ok) throw new Error('skills roster: ' + resp.status);
  const body = await resp.json();
  return (body.skills || []) as SkillRosterEntry[];
}

/** getSkillContent fetches a CAS blob by hash. The server marks it immutable
 * (cache-forever-by-hash) so the browser cache makes repeat opens near-instant;
 * the store keeps an in-memory copy on top of that. */
export async function getSkillContent(sha256: string): Promise<string> {
  const resp = await apiFetch('/skills/' + encodeURIComponent(sha256));
  if (!resp.ok) throw new Error('skill content: ' + resp.status);
  return resp.text();
}

// ---- enrollment (onboarding empty-state CTA, VAL-FLEET-015) --------------------

/** mintEnrollToken mints a display-once enrollment token. The returned
 * token/install_cmd must live ONLY in ephemeral component state — never in
 * the store, localStorage, or anything that survives navigation
 * (VAL-FLEET-016). */
export async function mintEnrollToken(name: string): Promise<EnrollTokenMint> {
  const resp = await apiFetch('/enroll/token', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name }),
  });
  if (!resp.ok) throw new Error('enroll token: ' + resp.status);
  return (await resp.json()) as EnrollTokenMint;
}

// ---- admin actions ------------------------------------------------------------

/** postFreeze initiates the emergency fleet freeze (four-eyes: this queues a
 * pending approval; a distinct approver co-signs). */
export async function postFreeze(reason: string, ttlSeconds?: number): Promise<Response> {
  const body: Record<string, unknown> = { reason };
  if (ttlSeconds && ttlSeconds > 0) body.ttl_s = ttlSeconds;
  return apiFetch('/freeze', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
}

// ---- free-win admin actions (revamp B2: wire the zero-UI endpoints) ------------

/** rollbackConfig re-assigns a prior IMMUTABLE config rev as the org default and
 * re-issues every deployed device's DesiredState with a bumped, re-signed version
 * (POST /v1/configs/{id}/rollback). CapDeploy; audited server-side. `id` is the
 * owning named config; `rev` is the target content hash. */
export async function rollbackConfig(configId: string, rev: string): Promise<Response> {
  return apiFetch('/configs/' + encodeURIComponent(configId) + '/rollback', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ rev }),
  });
}

/** revokeDev offboards a device (POST /v1/devs/{id}/revoke): denylists its cert
 * serials, purges friend edges/blocks, and flips its tile to revoked. CapManageAdmins;
 * the mutation is CSRF+Idempotency-wrapped by apiFetch. Idempotent server-side. */
export async function revokeDev(devId: string): Promise<Response> {
  return apiFetch('/devs/' + encodeURIComponent(devId) + '/revoke', { method: 'POST' });
}

/** revokeConsent forces a scope opt-out for a device (admin plane is revoke-only,
 * never grant): POST /v1/consent {dev_id, scope, action:"revoke"}. CapManageConsent;
 * runs the two-phase purge server-side. */
export async function revokeConsent(devId: string, scope: string): Promise<Response> {
  return apiFetch('/consent', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ dev_id: devId, scope, action: 'revoke' }),
  });
}

/** breakGlass consumes a single-use emergency credential (POST /v1/auth/break-glass)
 * to mint an emergency admin session when SSO is unavailable. On 200 the server sets
 * the session cookie; the caller re-reads /v1/me (initSession) to load it. */
export async function breakGlass(credential: string): Promise<Response> {
  return apiFetch('/auth/break-glass', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ credential }),
  });
}

// ---- admin↔dev threads (§D bi-directional secured chat) ------------------------

/** One thread message row — GET /v1/threads/{id}. `from` is "admin" for a message
 * the console originated, else the dev id. `body` is OMITTED for a read-only
 * auditor (the server-side PII carve-out, VAL-AUDIT-003). These shapes mirror the
 * spine handler (internal/server/threads.go) and are hand-written on purpose: the
 * threads routes are intentionally NOT in the OpenAPI snapshot, so they never
 * appear in the generated api.gen.ts. */
export interface ThreadMessage {
  seq: number;
  from: string;
  kind: string;
  at: string;
  body?: string;
}

/** A thread read payload — GET /v1/threads/{id}. `body_redacted` is true when the
 * auditor carve-out stripped bodies server-side (metadata-only). */
export interface ThreadRead {
  thread_id: string;
  messages: ThreadMessage[];
  body_redacted: boolean;
}

/** getThread reads one admin↔dev thread (GET /v1/threads/{id}). The id colon in
 * "admin:<dev>" round-trips through encodeURIComponent (the server decodes the
 * path segment back). A read GET carries no CSRF/idempotency (SPA-016). */
export async function getThread(threadId: string): Promise<ThreadRead> {
  const resp = await apiFetch('/threads/' + encodeURIComponent(threadId));
  if (!resp.ok) throw new Error('thread: ' + resp.status);
  return (await resp.json()) as ThreadRead;
}

/** postThreadMessage sends an admin→dev chat message (POST /v1/threads/{id}). The
 * apiFetch wrapper attaches X-CSRF-Token + a fresh Idempotency-Key ULID; the
 * server assigns the seq and returns 201 {seq, thread_id}. The raw Response is
 * returned so the caller can branch on resp.ok / read the seq (mirrors postFreeze).
 * The message body must be non-empty; the server rejects an empty body with 400. */
export async function postThreadMessage(threadId: string, body: string): Promise<Response> {
  return apiFetch('/threads/' + encodeURIComponent(threadId), {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ body }),
  });
}

// ---- config revs (AssignWizard picker source) ----------------------------------

/** getConfigRevs lists the flattened, content-addressed config revs the
 * AssignWizard binds a deploy to (the `config_revs` of GET /v1/configs). */
export async function getConfigRevs(): Promise<ConfigRev[]> {
  const resp = await apiFetch('/configs');
  if (!resp.ok) throw new Error('configs: ' + resp.status);
  const body = await resp.json();
  return (body.config_revs || []) as ConfigRev[];
}

// ---- assignments & deploy (§B, VAL-DEPLOY-*) -----------------------------------

/** createAssignment binds a config rev to a deploy target (POST /v1/assignments).
 * A single-dev target returns {assignment} (201); a fleet-wide "*" target returns
 * {pending, approval_id, assignment} (202) — the four-eyes gate (VAL-DEPLOY-003).
 * status is surfaced so the caller can branch on 202 vs 201. */
export interface CreateAssignmentResult {
  status: number;
  pending: boolean;
  approval_id?: string;
  assignment?: Assignment;
  error?: string;
}
export async function createAssignment(a: {
  target: string;
  config_id: string;
  rev: string;
  deploy: { mode: string; cadence?: { every: string } };
  window?: { days: string[]; start: string; end: string; tz: string };
}): Promise<CreateAssignmentResult> {
  const resp = await apiFetch('/assignments', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(a),
  });
  const body = (await resp.json().catch(() => ({}))) as Record<string, unknown>;
  return {
    status: resp.status,
    pending: resp.status === 202,
    approval_id: body.approval_id as string | undefined,
    assignment: body.assignment as Assignment | undefined,
    error: resp.ok ? undefined : (body.error as string) || `assign: ${resp.status}`,
  };
}

/** listAssignments fetches the assignment roster (active + pending). */
export async function listAssignments(): Promise<Assignment[]> {
  const resp = await apiFetch('/assignments');
  if (!resp.ok) throw new Error('assignments: ' + resp.status);
  const body = await resp.json();
  return (body.assignments || []) as Assignment[];
}

/** deleteAssignment removes an assignment by id. */
export async function deleteAssignment(id: string): Promise<Response> {
  return apiFetch('/assignments/' + encodeURIComponent(id), { method: 'DELETE' });
}

/** deployAssignment is the MANUAL deploy trigger: pressing Deploy is the ONLY
 * client trigger (VAL-DEPLOY-007). It POSTs {assignment_id} to /v1/deploy. */
export async function deployAssignment(assignmentId: string): Promise<Response> {
  return apiFetch('/deploy', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ assignment_id: assignmentId }),
  });
}

/** listDeploys fetches the deploy-history log newest-first (VAL-DEPLOY history). */
export async function listDeploys(): Promise<DeployRecord[]> {
  const resp = await apiFetch('/deploys');
  if (!resp.ok) throw new Error('deploys: ' + resp.status);
  const body = await resp.json();
  return (body.deploys || []) as DeployRecord[];
}

// ---- four-eyes approvals (VAL-DEPLOY-005/006) ----------------------------------

/** listApprovals fetches the pending four-eyes queue (VAL-DEPLOY-005). */
export async function listApprovals(): Promise<Approval[]> {
  const resp = await apiFetch('/approvals');
  if (!resp.ok) throw new Error('approvals: ' + resp.status);
  const body = await resp.json();
  return (body.approvals || []) as Approval[];
}

/** approveApproval co-signs a pending four-eyes request (VAL-DEPLOY-006). The
 * server refuses a self-approval (403); the UI also disables it (VAL-DEPLOY-004). */
export async function approveApproval(id: string): Promise<Response> {
  return apiFetch('/approvals/' + encodeURIComponent(id) + '/approve', { method: 'POST' });
}

/** rejectApproval rejects a pending four-eyes request (VAL-DEPLOY-006). */
export async function rejectApproval(id: string): Promise<Response> {
  return apiFetch('/approvals/' + encodeURIComponent(id) + '/reject', { method: 'POST' });
}

// ---- teams / admin management (VAL-SPA-TEAMS-UI-001) ----------------------------

/** listAdmins fetches the org principal roster (sub, role, teams) the Teams
 * management view renders. CapManageAdmins-gated server-side (403 otherwise). */
export async function listAdmins(): Promise<Admin[]> {
  const resp = await apiFetch('/admins');
  if (!resp.ok) throw new Error('admins: ' + resp.status);
  const body = await resp.json();
  return (body.admins || []) as Admin[];
}

/** setAdminTeams binds the delegated team scope an admin may act within —
 * PUT /v1/admins/{sub}/teams (GAP-005). "*" grants fleet scope; an empty list
 * confines the principal to nothing (fails closed on CanTarget). */
export async function setAdminTeams(sub: string, teams: string[]): Promise<Response> {
  return apiFetch('/admins/' + encodeURIComponent(sub) + '/teams', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ teams }),
  });
}

// ---- suggestion review queue (VAL-DEPLOY-014/015) ------------------------------

/** listSuggestions fetches the SuggestionReviewQueue (VAL-DEPLOY-014). */
export async function listSuggestions(state?: string): Promise<SuggestionView[]> {
  const qs = state ? '?state=' + encodeURIComponent(state) : '';
  const resp = await apiFetch('/suggestions' + qs);
  if (!resp.ok) throw new Error('suggestions: ' + resp.status);
  const body = await resp.json();
  return (body.suggestions || []) as SuggestionView[];
}

/** acceptSuggestion accepts a suggestion — an audited server write (VAL-DEPLOY-015). */
export async function acceptSuggestion(id: string): Promise<Response> {
  return apiFetch('/suggestions/' + encodeURIComponent(id) + '/accept', { method: 'POST' });
}

/** rejectSuggestion rejects a suggestion — an audited server write (VAL-DEPLOY-015). */
export async function rejectSuggestion(id: string): Promise<Response> {
  return apiFetch('/suggestions/' + encodeURIComponent(id) + '/reject', { method: 'POST' });
}

// ---- health -------------------------------------------------------------------

/** checkHealthz probes GET /v1/healthz once. Called ONLY on focus/visibility
 * regain (SPA-027) — never from a timer. */
export async function checkHealthz(): Promise<boolean> {
  try {
    const resp = await fetch('/v1/healthz', { credentials: 'include' });
    if (resp.ok) {
      markOnline();
      return true;
    }
    return false;
  } catch {
    markOffline();
    return false;
  }
}

// ---- ULID ---------------------------------------------------------------------

const CROCKFORD = '0123456789ABCDEFGHJKMNPQRSTVWXYZ';

/** ulid mints a real ULID: 48-bit ms timestamp + 80 random bits, Crockford
 * base32 (RES-11a Idempotency-Key shape). */
export function ulid(): string {
  let ts = Date.now();
  const time = new Array(10);
  for (let i = 9; i >= 0; i--) {
    time[i] = CROCKFORD[ts % 32];
    ts = Math.floor(ts / 32);
  }
  const rand = new Uint8Array(16);
  crypto.getRandomValues(rand);
  let out = time.join('');
  for (let i = 0; i < 16; i++) {
    out += CROCKFORD[rand[i] % 32];
  }
  return out;
}
