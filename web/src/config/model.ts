// Pure, framework-free logic for the config editor + diff + assignment surface.
//
// Everything the CONFIG-* contracts assert about RENDERING lives here as pure
// functions so it is provable under node (web/test/config_check.ts, compiled by
// cmd/tokenomicsd/spa_config_test.go) and re-used verbatim by the Preact view
// (web/src/views/configs.tsx). The invariant across all of it: the SPA renders
// what the spine ships and RE-DERIVES NOTHING (P0/P12) — it formats, groups, and
// gates, but never recomputes a diff, a ratio, an aggregate, or a formula.

// ---- server payload shapes (mirror internal/server + internal/core) ----------

export interface ConfigRevEntry {
  id: string; // content-addressed rev hash — DELETE + cache key (VAL-CONFIG-003/018)
  config_id: string; // owning named config — set-org-default target (VAL-CONFIG-004)
  rev: string;
  name: string;
  policy: Record<string, unknown>;
  is_org_default: boolean;
  draft?: boolean;
  created_by?: string;
  created_at: string;
}

export interface ConfigListResponse {
  configs?: unknown; // nested store.Config (spine transcripts) — the SPA ignores it
  config_revs: ConfigRevEntry[];
  org_default_id: string; // the rev id carrying the ★ (VAL-CONFIG-001)
  org_default: { set: boolean; config_id?: string; rev?: string };
}

export interface PolicyDiffEntry {
  op: string;
  id: string;
  label: string;
  from?: string;
  to?: string;
}
export interface PolicyDiffGroup {
  kind: string;
  title: string;
  entries: PolicyDiffEntry[];
}
export interface PolicyDiff {
  groups: PolicyDiffGroup[];
}

export interface DevDelta {
  dev_id: string;
  current: number;
  desired: number;
  ratio: number;
  weight: number;
}
export interface FleetDeltaResult {
  schema_version: string;
  per_dev: DevDelta[];
  aggregate: number;
  formula: string;
}

export interface PreviewResponse {
  schema_version: string;
  diff: PolicyDiff;
  fleet_delta: FleetDeltaResult;
  affected: number;
  has_spend: boolean;
  caveat?: string;
}

// ---- VAL-CONFIG-010/011: structured, grouped diff render model ---------------

// Known diff group kinds and ops. The vocabulary is ADDITIVE (P20): a payload
// carrying an unknown kind or op is LOGGED and skipped, never thrown on
// (VAL-CONFIG-011).
export const KNOWN_DIFF_KINDS = new Set(['rec', 'section']);
export const KNOWN_DIFF_OPS = new Set(['added', 'removed', 'changed']);

// OP_CUES encodes each op as icon + label + hue — NOT color alone
// (colorblind-safe, VAL-CONFIG-010). The glyphs (＋/－/～) carry the meaning
// independent of hue.
export const OP_CUES: Record<string, { icon: string; label: string; hue: string }> = {
  added: { icon: '＋', label: 'Added', hue: 'var(--diff-added, #1a7f37)' },
  removed: { icon: '－', label: 'Removed', hue: 'var(--diff-removed, #b35900)' },
  changed: { icon: '～', label: 'Changed', hue: 'var(--diff-changed, #0969da)' },
};

export interface RenderDiffEntry extends PolicyDiffEntry {
  icon: string;
  opLabel: string;
  hue: string;
}
export interface RenderDiffGroup {
  kind: string;
  title: string;
  entries: RenderDiffEntry[];
}
export interface RenderableDiff {
  groups: RenderDiffGroup[];
  skippedGroups: number;
  skippedEntries: number;
}

/** renderableDiff turns a server PolicyDiff into a render model, LOGGING and
 * dropping any unknown group kind or entry op while keeping the rest
 * (VAL-CONFIG-011). It never throws. */
export function renderableDiff(diff: PolicyDiff | null | undefined): RenderableDiff {
  const out: RenderableDiff = { groups: [], skippedGroups: 0, skippedEntries: 0 };
  if (!diff || !Array.isArray(diff.groups)) return out;
  for (const g of diff.groups) {
    if (!g || !KNOWN_DIFF_KINDS.has(g.kind)) {
      console.warn('policydiff: skipping unknown group kind', g && g.kind);
      out.skippedGroups++;
      continue;
    }
    const entries: RenderDiffEntry[] = [];
    for (const e of g.entries || []) {
      const cue = OP_CUES[e.op];
      if (!cue || !KNOWN_DIFF_OPS.has(e.op)) {
        console.warn('policydiff: skipping unknown op', e && e.op);
        out.skippedEntries++;
        continue;
      }
      entries.push({ ...e, icon: cue.icon, opLabel: cue.label, hue: cue.hue });
    }
    out.groups.push({ kind: g.kind, title: g.title, entries });
  }
  return out;
}

// ---- VAL-CONFIG-012/013: per-dev DeltaPill + verbatim formula ----------------

/** fmtMult formats a multiplier for DISPLAY only (2 decimals). The RAW payload
 * values ride in data-attributes for evidence; this never changes them. */
export function fmtMult(x: number): string {
  if (typeof x !== 'number' || !isFinite(x)) return '—';
  return x.toFixed(2);
}

/** deltaPillText renders "×current → ×desired (×ratio)" using the RATIO the
 * server shipped — never desired/current recomputed client-side (VAL-CONFIG-012,
 * WS-ADR-15). */
export function deltaPillText(d: DevDelta): string {
  return `×${fmtMult(d.current)} → ×${fmtMult(d.desired)} (×${fmtMult(d.ratio)})`;
}

/** formulaText returns the server FleetDeltaResult.Formula VERBATIM — the
 * claim-honesty invariant (VAL-CONFIG-013, RES-23). It is rendered byte-identical;
 * nothing here paraphrases or re-derives it. */
export function formulaText(fd: FleetDeltaResult | null | undefined): string {
  return fd && typeof fd.formula === 'string' ? fd.formula : '';
}

// ---- VAL-CONFIG-014/015: affected count + no-spend caveat --------------------

/** affectedCount returns the server-provided affected-dev count (VAL-CONFIG-014). */
export function affectedCount(pv: PreviewResponse): number {
  return typeof pv.affected === 'number' ? pv.affected : 0;
}

/** spendFigure returns the raw figure when the fleet has spend, else "—" so a
 * missing-data preview never shows a misleading zero (VAL-CONFIG-015, P13). */
export function spendFigure(pv: PreviewResponse, raw: string): string {
  return pv.has_spend ? raw : '—';
}

/** spendCaveat returns the server-authored caveat when there is no spend data,
 * else "" (VAL-CONFIG-015; the copy is server-owned, SEAM-I18N-SERVER). */
export function spendCaveat(pv: PreviewResponse): string {
  return pv.has_spend ? '' : pv.caveat || '';
}

// ---- VAL-CONFIG-016: aggregate before→after arc (DiffView only) --------------

export interface AggregateArc {
  from: number; // the neutral baseline the arc animates FROM
  to: number; // fleet_delta.aggregate — the RATIO (never the hero's absolute)
  show: boolean; // hidden when there is no spend (would be a misleading 1.0)
}

/** aggregateArc models the before→after arc the DiffView draws for
 * fleet_delta.Aggregate. It belongs to the edit→preview path only and is a
 * RATIO, distinct from the always-on hero's absolute figure (RES-3b,
 * VAL-CONFIG-016). This function deliberately reads ONLY the preview payload — it
 * never touches the dashboard summary signal. */
export function aggregateArc(pv: PreviewResponse): AggregateArc {
  return { from: 1, to: pv.fleet_delta ? pv.fleet_delta.aggregate : 1, show: !!pv.has_spend };
}

// ---- VAL-CONFIG-017: PolicyDoc sensitivity — the reconciled RES-4 keys --------

export interface PolicyDocSensitivity {
  default_sensitive: boolean;
  non_sensitive_repos: string[];
  required_auth_for_sensitive: string[];
}

// The THREE exact RES-4 keys the editor binds — NOT `non_sensitive_remotes`, and
// INCLUDING `required_auth_for_sensitive` (VAL-CONFIG-017).
export const SENSITIVITY_KEYS = [
  'default_sensitive',
  'non_sensitive_repos',
  'required_auth_for_sensitive',
] as const;

/** decodeSensitivity binds ONLY the three reconciled RES-4 keys, dropping any
 * other key (a `non_sensitive_remotes` fixture is not the accepted shape,
 * VAL-CONFIG-017). It is fail-safe: missing/wrong-typed fields default to the
 * fail-closed empty shape. */
export function decodeSensitivity(raw: unknown): PolicyDocSensitivity {
  const o = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>;
  return {
    default_sensitive: o.default_sensitive === true,
    non_sensitive_repos: asStringArray(o.non_sensitive_repos),
    required_auth_for_sensitive: asStringArray(o.required_auth_for_sensitive),
  };
}

function asStringArray(v: unknown): string[] {
  return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [];
}

// ---- VAL-CONFIG-007: raw tab round-trips unknown fields ----------------------

/** parseRawPolicy parses the raw advanced-tab text into the in-memory policy
 * object. Both the SchemaForm and the raw tab bind this SAME object, so unknown
 * fields ride through untouched. Throws on invalid JSON (surfaced as a lint
 * error). */
export function parseRawPolicy(text: string): Record<string, unknown> {
  const v = JSON.parse(text);
  if (!v || typeof v !== 'object' || Array.isArray(v)) {
    throw new Error('policy must be a JSON object');
  }
  return v as Record<string, unknown>;
}

/** serializePolicy serializes the in-memory policy object back to raw text.
 * Because the WHOLE object (including unknown/forward-compat fields) is kept and
 * re-serialized, an unknown field survives a round-trip byte-for-byte
 * (VAL-CONFIG-007, P20). */
export function serializePolicy(obj: Record<string, unknown>): string {
  return JSON.stringify(obj, null, 2);
}

// ---- VAL-CONFIG-018: LRU-bounded content-addressed config-rev cache ----------

/** LRUConfigCache caches immutable config revs by their content-addressed id,
 * bounded at 128 entries with least-recently-used eviction. Eviction is safe
 * because a rev is re-fetchable by id (content-addressed, P16, VAL-CONFIG-018). */
export class LRUConfigCache {
  private map = new Map<string, ConfigRevEntry>();
  constructor(private max = 128) {}

  get(id: string): ConfigRevEntry | undefined {
    const v = this.map.get(id);
    if (v !== undefined) {
      this.map.delete(id); // re-insert → most-recently-used
      this.map.set(id, v);
    }
    return v;
  }

  put(id: string, entry: ConfigRevEntry): void {
    if (this.map.has(id)) this.map.delete(id);
    this.map.set(id, entry);
    while (this.map.size > this.max) {
      const oldest = this.map.keys().next().value as string | undefined;
      if (oldest === undefined) break;
      this.map.delete(oldest);
    }
  }

  has(id: string): boolean {
    return this.map.has(id);
  }
  get size(): number {
    return this.map.size;
  }
  keys(): string[] {
    return [...this.map.keys()];
  }
}

// ---- VAL-CONFIG-006: SchemaForm generated from the openapi Policy schema ------

export interface JSONSchema {
  type?: string;
  properties?: Record<string, JSONSchema>;
  items?: JSONSchema;
  required?: string[];
  format?: string;
  additionalProperties?: JSONSchema | boolean;
  description?: string;
}

export interface SchemaField {
  name: string;
  type: string;
  control: 'text' | 'number' | 'checkbox' | 'array' | 'object';
  required: boolean;
  item?: SchemaField; // for arrays
  fields?: SchemaField[]; // for objects
}

/** schemaFormFields walks a JSON-schema (the openapi `Policy` component,
 * VAL-SPA-006) into an ordered list of form controls. A newly-added schema
 * property yields a new control with ZERO hand-written UI change (vision §C
 * extensibility, VAL-CONFIG-006) — the view renders whatever this returns. */
export function schemaFormFields(schema: JSONSchema | undefined): SchemaField[] {
  if (!schema || schema.type !== 'object' || !schema.properties) return [];
  const required = new Set(schema.required || []);
  const names = Object.keys(schema.properties).sort(); // stable, deterministic order
  return names.map((name) => fieldOf(name, schema.properties![name], required.has(name)));
}

function fieldOf(name: string, prop: JSONSchema, required: boolean): SchemaField {
  const control = controlFor(prop);
  const f: SchemaField = { name, type: prop.type || 'string', control, required };
  if (control === 'array' && prop.items) {
    f.item = fieldOf('item', prop.items, false);
  }
  if (control === 'object' && prop.properties) {
    f.fields = schemaFormFields(prop);
  }
  return f;
}

function controlFor(prop: JSONSchema): SchemaField['control'] {
  switch (prop.type) {
    case 'boolean':
      return 'checkbox';
    case 'integer':
    case 'number':
      return 'number';
    case 'array':
      return 'array';
    case 'object':
      return 'object';
    default:
      return 'text';
  }
}

// ---- VAL-CONFIG-008: client JSON-Schema lint (the cheap gate) ----------------

export interface LintError {
  path: string;
  message: string;
}

/** lintPolicy runs a client-side JSON-Schema validation of the edited policy
 * against the openapi `Policy` schema — the cheap gate that must PASS before a
 * preview request fires (VAL-CONFIG-008). It reports type mismatches, missing
 * required properties, and array item-type violations. An empty result means the
 * policy may be previewed. */
export function lintPolicy(policy: unknown, schema: JSONSchema | undefined): LintError[] {
  const errs: LintError[] = [];
  if (!schema) return errs; // no schema yet ⇒ nothing to gate on
  validate(policy, schema, '$', errs);
  return errs;
}

function validate(value: unknown, schema: JSONSchema, path: string, errs: LintError[]): void {
  if (schema.type && !typeMatches(value, schema.type)) {
    errs.push({ path, message: `expected ${schema.type}, got ${jsType(value)}` });
    return; // a wrong-typed node can't be validated further
  }
  if (schema.type === 'object' && value && typeof value === 'object') {
    const obj = value as Record<string, unknown>;
    for (const req of schema.required || []) {
      if (!(req in obj) || obj[req] === undefined) {
        errs.push({ path: `${path}.${req}`, message: `missing required property "${req}"` });
      }
    }
    for (const [k, sub] of Object.entries(schema.properties || {})) {
      if (k in obj && obj[k] !== undefined) validate(obj[k], sub, `${path}.${k}`, errs);
    }
  }
  if (schema.type === 'array' && Array.isArray(value) && schema.items) {
    value.forEach((item, i) => validate(item, schema.items!, `${path}[${i}]`, errs));
  }
}

function typeMatches(value: unknown, type: string): boolean {
  switch (type) {
    case 'object':
      return !!value && typeof value === 'object' && !Array.isArray(value);
    case 'array':
      return Array.isArray(value);
    case 'string':
      return typeof value === 'string';
    case 'boolean':
      return typeof value === 'boolean';
    case 'number':
      return typeof value === 'number' && isFinite(value);
    case 'integer':
      return typeof value === 'number' && Number.isInteger(value);
    default:
      return true; // unknown schema type ⇒ don't block (fail-open on the client gate)
  }
}

function jsType(v: unknown): string {
  if (Array.isArray(v)) return 'array';
  if (v === null) return 'null';
  return typeof v;
}
