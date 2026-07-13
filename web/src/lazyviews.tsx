// Code-split route views (VAL-SPA-004). Each heavy, non-initial-route view is
// fetched on first navigation via a native dynamic import() — with esbuild
// Splitting=true + Format=esm (owned by the build side, cmd/tokenomicsd/web.go),
// every import() target becomes its own output chunk, so the entry bundle no
// longer carries the config editor, deploy console, per-dev drill, skill viewer,
// or audit log. Shared deps of two split views (e.g. markdown.tsx across detail
// + skills) hoist into a common chunk automatically.
//
// We deliberately do NOT use preact/compat's lazy()+Suspense: compat is not
// vendored, and adding it would trip the supply-chain allowlist (rule 8). This
// minimal hook-based loader reproduces the same behavior with ZERO new
// dependency, using only the already-vendored preact + preact/hooks, and is
// CSP-safe (chunks are same-origin ESM, no CDN). The router imports these
// wrappers in place of the static views; the wrappers share the views' names
// and prop shapes, so the router body is otherwise unchanged.
import type { ComponentType } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { loadViewCss } from './viewcss.js';

/**
 * lazyView returns a component that dynamically imports its module on mount and
 * renders the named export once resolved. `load` MUST be a bare `() =>
 * import('…')` arrow so esbuild sees a static import() specifier and can carve
 * the chunk (a computed specifier would defeat splitting).
 */
function lazyView<P>(load: () => Promise<Record<string, unknown>>, name: string, sheet?: string): ComponentType<P> {
  return function LazyView(props: P) {
    // setComp stores a COMPONENT (itself a function), so it must use the
    // functional updater form — `setComp(Comp)` would call Comp as an updater.
    const [Comp, setComp] = useState<ComponentType<P> | null>(null);
    const [failed, setFailed] = useState(false);

    useEffect(() => {
      let alive = true;
      // The view's own sheet (viewcss.ts) is fetched IN PARALLEL with its chunk —
      // both are cold on first navigation, so serializing them would cost a
      // round-trip. A failed sheet never fails the view (loadViewCss resolves).
      if (sheet) void loadViewCss(sheet);
      load()
        .then((mod) => {
          if (alive) setComp(() => mod[name] as ComponentType<P>);
        })
        .catch(() => {
          if (alive) setFailed(true);
        });
      return () => {
        alive = false;
      };
    }, []);

    if (failed) {
      return (
        <div class="view-lazy warn" role="alert" data-lazy-error="1">
          Failed to load this view — check your connection and reload.
        </div>
      );
    }
    if (!Comp) {
      return (
        <div class="view-lazy muted" aria-busy="true" data-lazy-loading="1">
          Loading…
        </div>
      );
    }
    return <Comp {...props} />;
  };
}

// ---- split boundaries -------------------------------------------------------
// Names + prop shapes mirror the real views so router.tsx only swaps the import
// source. `.jsx` specifiers resolve to the `.tsx` sources (repo convention).

// The SECONDARY nav routes. Only "/" (HomeView) is the landing route, so these were
// pure dead weight on first paint: eight views were bundled into ONE eager chunk
// (13.9 KB gz) of which a first paint executes exactly one — home. They are ordinary
// route views, so they ride the same lazy harness as the heavy ones; home stays
// static (splitting the landing route would only add a round-trip to first paint).
export const FleetView = lazyView<Record<never, never>>(() => import('./views/fleet.jsx'), 'FleetView', 'fleet');
export const UsageView = lazyView<Record<never, never>>(() => import('./views/usage.jsx'), 'UsageView', 'usage');
export const EnrollView = lazyView<Record<never, never>>(() => import('./views/enroll.jsx'), 'EnrollView', 'enroll');
export const SuggestionsView = lazyView<Record<never, never>>(() => import('./views/suggestions.jsx'), 'SuggestionsView', 'suggestions');
export const RolloutView = lazyView<Record<never, never>>(() => import('./views/rollout.jsx'), 'RolloutView', 'rollout');
export const ApprovalsView = lazyView<Record<never, never>>(() => import('./views/approvals.jsx'), 'ApprovalsView', 'approvals');
export const TeamsView = lazyView<Record<never, never>>(() => import('./views/teams.jsx'), 'TeamsView');

export const SimulatorView = lazyView<Record<never, never>>(() => import('./views/simulator.jsx'), 'SimulatorView', 'simulator');
export const ConfigsView = lazyView<Record<never, never>>(() => import('./views/configs.jsx'), 'ConfigsView', 'configs');
export const DeployView = lazyView<Record<never, never>>(() => import('./views/deploy.jsx'), 'DeployView', 'deploy');
export const AuditView = lazyView<Record<never, never>>(() => import('./views/audit.jsx'), 'AuditView', 'audit');
export const DevDetailView = lazyView<{ devId: string }>(() => import('./views/detail.jsx'), 'DevDetailView', 'detail');
// DevSkillsView + SkillView co-reside in skills.tsx → one shared skills chunk.
export const DevSkillsView = lazyView<{ devId: string }>(() => import('./views/skills.jsx'), 'DevSkillsView', 'skills');
export const SkillView = lazyView<{ sha: string }>(() => import('./views/skills.jsx'), 'SkillView', 'skills');
