// Pure deploy/approval/suggestion view-model logic (VAL-DEPLOY-*). Kept free of
// preact/DOM so it runs under node for the browser-independent logic floor
// (web/test/deploy_check.ts); the rendered views in web/src/views/deploy.tsx +
// suggestions.tsx bind these functions, and the live browser pass proves the same
// behaviors on the real surface.
import type { Approval, Assignment, AuthoredRec, DeployWindow } from '../api.gen.js';

// ---- AssignWizard form → payload --------------------------------------------

// AssignForm is the wizard's editable state. targetKind toggles single-dev vs
// fleet-wide; devId is required only for the single-dev case. mode toggles
// manual vs periodic; every/window apply to periodic.
export interface AssignForm {
  targetKind: 'dev' | 'all';
  devId: string;
  configId: string;
  rev: string;
  mode: 'manual' | 'periodic';
  every: string; // cadence, periodic only
  window?: DeployWindow;
}

export interface AssignPayload {
  target: string;
  config_id: string;
  rev: string;
  deploy: { mode: string; cadence?: { every: string } };
  window?: DeployWindow;
}

/** buildAssignPayload turns the wizard form into the POST /v1/assignments body.
 * target is "*" for a fleet-wide assign (VAL-DEPLOY-002) or "dev:<id>" for one
 * device (VAL-DEPLOY-001). A periodic deploy carries the cadence; a window is
 * carried verbatim as policy (VAL-DEPLOY-010). */
export function buildAssignPayload(f: AssignForm): AssignPayload {
  const target = f.targetKind === 'all' ? '*' : 'dev:' + f.devId;
  const deploy: AssignPayload['deploy'] = { mode: f.mode };
  if (f.mode === 'periodic') deploy.cadence = { every: f.every };
  const p: AssignPayload = { target, config_id: f.configId, rev: f.rev, deploy };
  if (f.window && (f.window.days.length > 0 || f.window.start || f.window.end || f.window.tz)) {
    p.window = f.window;
  }
  return p;
}

/** validateAssignForm returns a list of human-readable problems; empty ⇒ ready
 * to submit. It mirrors the server's own validation so the button can gate. */
export function validateAssignForm(f: AssignForm): string[] {
  const errs: string[] = [];
  if (f.targetKind === 'dev' && !f.devId) errs.push('choose a device');
  if (!f.configId || !f.rev) errs.push('choose a config revision');
  if (f.mode === 'periodic') {
    if (!f.every.trim()) errs.push('set a cadence (e.g. 24h)');
    else if (!/^\d+(\.\d+)?(ns|us|µs|ms|s|m|h)$/.test(f.every.trim())) errs.push('cadence must be a duration like 24h or 30m');
  }
  return errs;
}

// ---- periodic display (VAL-DEPLOY-009) --------------------------------------

/** cadenceLabel renders the cadence for display ("every 24h"). */
export function cadenceLabel(every: string | undefined): string {
  if (!every) return '';
  return 'every ' + every;
}

/** nextDeployLabel renders the server-provided next_deploy_at verbatim (parsed
 * to a locale string); "—" when absent. The SPA never computes this itself — it
 * comes straight from the Assignment payload (VAL-DEPLOY-009). */
export function nextDeployLabel(iso: string | undefined): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (isNaN(d.getTime())) return iso;
  return d.toLocaleString();
}

/** windowSummary renders a deploy window as a single line, or "" when unset
 * (VAL-DEPLOY-010). */
export function windowSummary(win: DeployWindow | undefined): string {
  if (!win) return '';
  const parts: string[] = [];
  if (win.days && win.days.length > 0) parts.push(win.days.map((d) => d[0].toUpperCase() + d.slice(1)).join(','));
  if (win.start && win.end) parts.push(win.start + '–' + win.end);
  if (win.tz) parts.push(win.tz);
  return parts.join(' ');
}

/** isPeriodic reports whether an assignment fires on a server-side cadence. */
export function isPeriodic(a: Assignment): boolean {
  return a.deploy?.mode === 'periodic';
}

// ---- four-eyes (VAL-DEPLOY-004) ---------------------------------------------

/** canApprove reports whether the signed-in principal (mySub) may co-sign the
 * approval. The four-eyes rule forbids the REQUESTER from approving their own
 * request — the UI disables the control, and the server independently enforces
 * distinctness (VAL-DEPLOY-004). An already-resolved request is never approvable. */
export function canApprove(appr: Approval, mySub: string): boolean {
  if (appr.state !== 'pending') return false;
  if (!mySub) return false;
  return appr.approved_by !== mySub;
}

/** selfApprovalReason explains why a disabled approve control is disabled (tooltip). */
export function selfApprovalReason(appr: Approval, mySub: string): string {
  if (appr.state !== 'pending') return 'already ' + appr.state;
  if (appr.approved_by === mySub) return 'four-eyes: you requested this — a distinct admin must approve';
  return '';
}

/** approvalTitle renders a short human label for a queued four-eyes op. */
export function approvalTitle(appr: Approval): string {
  const kindLabels: Record<string, string> = {
    assignment: 'Fleet-wide config assignment',
    freeze: 'Emergency fleet freeze',
    deploy: 'Fleet-wide deploy',
    'org-default-set': 'Set org-default config',
    'org-default-clear': 'Clear org-default config',
    rollback: 'Config rollback',
    'key-rotation': 'Signing key rotation',
    release: 'Release publish',
  };
  return kindLabels[appr.kind] || appr.kind;
}

// ---- suggestion review (VAL-DEPLOY-014) -------------------------------------

// SuggestionFields is the authored-rec projection the review queue renders
// verbatim (no third schema): name, url, multiplier, description.
export interface SuggestionFields {
  name: string;
  url: string;
  multiplier: number | null;
  description: string;
}

/** recFields projects the authored Recommendation to the four fields the
 * SuggestionReviewQueue renders verbatim (VAL-DEPLOY-014). The multiplier is the
 * effective_multiplier, falling back to token_multiplier; both absent ⇒ null. */
export function recFields(rec: AuthoredRec | undefined): SuggestionFields {
  if (!rec) return { name: '', url: '', multiplier: null, description: '' };
  const mult =
    typeof rec.effective_multiplier === 'number'
      ? rec.effective_multiplier
      : typeof rec.token_multiplier === 'number'
        ? rec.token_multiplier
        : null;
  return {
    name: rec.title || rec.id || '',
    url: rec.url || '',
    multiplier: mult,
    description: rec.description || '',
  };
}

// ---- freeze / deploy gating (VAL-DEPLOY-012) --------------------------------

/** deployDisabled reports whether deploy controls must be disabled in this
 * session. A fleet freeze disables deploy in EVERY open session (VAL-DEPLOY-012);
 * being offline disables deploy too (no optimistic writes, VAL-DEPLOY-013). */
export function deployDisabled(freezeActive: boolean, offline: boolean): boolean {
  return freezeActive || offline;
}
