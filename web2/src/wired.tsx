// The live-vs-preview registry (FRONTEND-V2-DESIGN.md §1, honesty creed / ADR-E1).
//
// Every surface the UI shows is either 'live' (bound to a real backend figure,
// rendered verbatim) or 'preview' (bound to the mock layer, and it MUST wear a
// <PreviewPill/>). The backend swarm (W4) flips entries here one at a time as
// routes land — a contract test pins each flip — so the UI never silently lies
// and never outruns the server.
import { t } from './i18n.js';

export type Wire = 'live' | 'preview';

/** Surface → wire status. Keys are dotted surface ids (hub or panel). In W0
 *  every surface is preview: no v2 route is wired yet. */
export const wired: Record<string, Wire> = {
  'pulse': 'preview',
  'pulse.vitals': 'preview',
  'pulse.spine': 'preview',
  // LIVE: GET /v1/fleet/usage/timeseries — verbatim server data + coverage stamp.
  'pulse.spend': 'live',
  'pulse.anomalies': 'preview',
  'pulse.nba': 'preview',
  'pulse.activity': 'preview', // swap to 'live' when the shared SSE channel is adopted
  'spend': 'preview',
  // LIVE: tokens/day reuses GET /v1/fleet/usage/timeseries (verbatim + coverage).
  'spend.live': 'live',
  'spend.perday': 'preview',
  'spend.sections': 'preview',
  'spend.pareto': 'preview',
  'spend.unit': 'preview',
  'levers': 'preview',
  // The Rollouts hub is MIXED: prepare (stage) is a projection, the install
  // console's checkpoints/timeline/terminal are backend surfaces — but the
  // operate cluster is LIVE (GET /v1/rollouts, verbatim ring state). So the
  // pills are per PANEL: a hub-level pill would stamp live data as preview.
  'rollouts': 'preview',
  'rollouts.stage': 'preview',   // projected impact + staged POST (W4 flip)
  'rollouts.console': 'preview', // phase EVENTS / timeline / terminal (P2/P3b)
  'fleet': 'preview',
  // LIVE: GET /v1/fleet roster (devices + summary rendered verbatim).
  'fleet.devices': 'live',
  'fleet.trend': 'preview',
  'fleet.compliance': 'preview',
  'fleet.chat': 'preview',
  'fleet.teams': 'preview',
  'fleet.enroll': 'preview',
  'fleet.bulk': 'preview',
  'trust': 'preview',
  // LIVE: GET /v1/approvals (CapApprove) + GET /v1/audit (CapReadAudit) + /v1/audit/export.
  'trust.approvals': 'live',
  'trust.audit': 'live',
  'trust.ledger': 'preview',        // derived from the real catalog, but bands are assumed
  'trust.receipts': 'preview',      // mock proof artifacts until the signed-receipt endpoint
  'trust.approvals.cancel': 'preview', // requester-cancel lands in a later wave
  'org': 'preview',
  // LIVE: GET /v1/admins (CapManageAdmins, Owner) + role/teams mutations.
  'org.admins': 'live',
  // LIVE: the org-settings cluster reads GET /v1/org/settings and renders ONLY what the
  // server holds — an absent field shows "—", never a plausible default. (These four
  // used to render i18n literals as if they were the tenant's configuration: an invented
  // SSO issuer, "365 days" of audit retention that FORK-6 says must never exist, a
  // hardcoded "usage-sharing: opt-in" privacy claim, and a fabricated tenant roster.)
  // Branding also WRITES: PUT /v1/org/settings, with the server's WCAG contrast refusal
  // surfaced verbatim. Live-verified against a real server 2026-07-13.
  'org.sso': 'live',
  'org.branding': 'live',
  'org.retention': 'live',
  'org.defaults': 'live',
  'kit': 'preview', // the /v2/kit ui-kit gallery is all mock, by definition
};

/** Is this surface bound to real server data? Unknown surfaces are preview
 *  (fail-honest: an unregistered surface is treated as not-yet-wired). */
export const isLive = (surface: string): boolean => wired[surface] === 'live';

/** The honesty mark. Any surface fed by the mock layer renders this pill; a live
 *  surface omits it. `surface` lets a caller drop it in unconditionally and have
 *  it disappear the moment the registry flips that surface to 'live'. */
export function PreviewPill({ surface }: { surface?: string }) {
  if (surface && isLive(surface)) return null;
  return (
    <span class="preview-pill" role="note" title={t('preview.tip')}>
      {t('preview')}
    </span>
  );
}
