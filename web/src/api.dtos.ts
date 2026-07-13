// Hand-authored response DTOs for the /v1 admin surface.
//
// These shapes mirror the live handlers (internal/server) but are NOT described
// as OpenAPI `components.schemas`, so they cannot be generated from the snapshot.
// They live here — hand-maintained — and are RE-EXPORTED from api.gen.ts (which
// IS generated from openapi.snapshot.json, VAL-SPA-006) so every importer keeps a
// single `./api.gen.js` entry point. `go generate ./cmd/tokenomicsd` regenerates
// api.gen.ts and NEVER clobbers this file.

// Session info after auth — GET /v1/me.
export interface Session {
  sub: string;
  email?: string;
  role: 'owner' | 'admin' | 'team-admin' | 'approver' | 'auditor' | 'viewer' | string;
  capabilities: string[];
  csrf_token?: string;
  break_glass?: boolean;
}

// One org principal row from GET /v1/admins (internal/server Admin). `teams` is
// the delegated team scope a team-scoped role (team-admin/approver) may act
// within (GAP-005); "*" ⇒ fleet scope; absent/empty ⇒ fails closed on CanTarget.
export interface Admin {
  sub: string;
  email?: string;
  role: Session['role'];
  teams?: string[];
  created_at?: string;
}

// Per-dev consent block (P18 enumerated lifecycle). ANY other status value
// must be decoded fail-closed to 'revoked' (P20, VAL-FLEET-014) — see
// web/src/fleetmodel.ts normalizeConsentStatus.
export interface ConsentInfo {
  scopes: string[];
  status: 'granted' | 'revoked' | 'pending' | 'purged' | string;
}

// One per-rec apply failure on a fleet row (red corner badge / DevDrawer).
export interface ApplyError {
  rec_id: string;
  msg: string;
}

// Device state row from the fleet feed — GET /v1/fleet. Extensible: the SSE
// `fleet-tile` patch topic merges partial objects of this shape by dev_id
// (payload shape {dev_id, patch}). multiplier_effective/tokens_30d are ABSENT
// — never zero-filled — without consent or a report (honest-empty).
export interface DevState {
  dev_id: string;
  name?: string;
  status?: 'active' | 'revoked' | 'deprovisioned' | string;
  os?: string;
  arch?: string;
  hostname?: string; // inventory-consent-gated; absent without consent
  agent_ver?: string;
  cli_ver?: string;
  build_id?: string;
  team_id?: string;
  enrolled_at?: string;
  last_seen?: string;
  consents?: ConsentInfo;
  multiplier_effective?: number;
  tokens_30d?: number;
  active_recs?: string[];
  applied_rev?: string;
  desired_rev?: string;
  drift?: boolean;
  apply_errors?: ApplyError[];
  last_report_at?: string;
  [extra: string]: unknown;
}

// Cold-load fleet summary (RES-3b) — FIRST /v1/fleet page + the `fleet-summary`
// SSE event. aggregate_multiplier is the ABSOLUTE token-weighted geometric
// mean of current per-dev multipliers; null ⇒ render "—" (NEVER ×1). It is a
// DIFFERENT value from the edit→preview FleetDelta RATIO — never substitute
// one for the other (VAL-FLEET-005/006/008).
export interface FleetSummary {
  aggregate_multiplier: number | null;
  aggregate_multiplier_prior?: number; // ABSENT ⇒ hero shows no delta sub-claim
  aggregate_devs: number;
  // Roster size — the ONLY honest denominator for the status counters below,
  // which all count over the whole fleet. aggregate_devs counts just the
  // consented, multiplier-carrying subset, so `online / aggregate_devs` reads
  // "1450% online" (VAL-FLEET-033). Optional: a server predating the field
  // sends nothing, and the UI must show "—" rather than invent a ratio.
  devs?: number;
  online: number;
  revoked: number;
  stale: number;
  on_latest: number;
  drift: number;
  pending: number;
  pending_rollout_pct: number;
  apply_errors: number;
  freeze: boolean;
}

// Fleet page response — GET /v1/fleet. summary rides ONLY the first page.
export interface FleetPage {
  devs: DevState[];
  next?: string;
  etag: string;
  generated_at: string;
  summary?: FleetSummary;
}

// Display-once enrollment token — POST /v1/enroll/token (VAL-FLEET-015).
// token/install_cmd are shown ONCE and never persisted client-side (P9,
// VAL-FLEET-016).
export interface EnrollTokenMint {
  id: string;
  name: string;
  token: string;
  expires_at: string;
  install_cmd: string;
}

// One hash-chained audit entry — GET /v1/audit (internal/audit.Entry).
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

// One skill roster row — GET /v1/devs/{id}/skills.
export interface SkillRosterEntry {
  name: string;
  sha256: string;
  harness: string;
  seen_at: string;
}

// Config revision — one flattened entry of GET /v1/configs' `config_revs`.
// `id` is the content-addressed rev hash (DELETE + LRU-cache key,
// VAL-CONFIG-003/018); `config_id` is the owning named config (the
// PUT /v1/configs/{config_id}/default target, VAL-CONFIG-004). The SPA's richer
// editor/diff/preview view-model types live in web/src/config/model.ts.
export interface ConfigRev {
  id: string;
  config_id: string;
  rev: string;
  name: string;
  policy: Record<string, unknown>;
  is_org_default: boolean;
  draft?: boolean;
  created_by?: string;
  created_at: string;
}

// ---- Assignments & deploy (§B assign/deploy a config, VAL-DEPLOY-*) ----------

export interface Cadence {
  every: string;
}

export interface DeployWindow {
  days: string[];
  start: string;
  end: string;
  tz: string;
}

export interface DeploySpec {
  mode: 'manual' | 'periodic' | string;
  cadence?: Cadence;
}

// A fleet-wide ("*") assignment is created state="pending" behind approval_id and
// does not execute until approved (VAL-DEPLOY-003); next_deploy_at is the
// server-computed next periodic run (VAL-DEPLOY-009).
export interface Assignment {
  id: string;
  target: string;
  config_id: string;
  rev: string;
  deploy: DeploySpec;
  window?: DeployWindow;
  state: 'active' | 'pending' | string;
  approval_id?: string;
  next_deploy_at?: string;
  created_by?: string;
  created_at: string;
}

export interface DeployRecord {
  id: string;
  assignment_id: string;
  target: string;
  config_id: string;
  rev: string;
  mode: 'manual' | 'periodic' | string;
  actor: string;
  at: string;
}

// approved_by is the requester; a requester can never approve their own request
// (server-enforced distinctness, VAL-DEPLOY-004).
export interface Approval {
  id: string;
  kind: string;
  target?: string;
  approved_by: string;
  approved2_by?: string;
  state: 'pending' | 'approved' | 'rejected' | string;
  payload?: Record<string, string>;
  created_at: string;
  // Co-sign deadline (revamp B1 server: ApprovalTTL, default 24h). ABSENT/zero
  // ⇒ no expiry (migration-safe). A co-sign after this returns 409 (expired).
  expires_at?: string;
}

export interface AuthoredRec {
  id: string;
  title: string;
  description?: string;
  url?: string;
  effective_multiplier?: number;
  token_multiplier?: number;
  category?: string;
  [extra: string]: unknown;
}

export interface SuggestionView {
  id: string;
  thread_id: string;
  state: 'pending' | 'accepted' | 'rejected' | string;
  rec: AuthoredRec;
}
