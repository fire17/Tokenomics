// Router (FRONTEND-V2-DESIGN.md §2, the-loop IA). Seven hubs, each a lazy
// code-split chunk with its own CSS injected on arrival (ui/cssloader.ts). The
// shell + tokens are the only first-paint payload; a hub's JS and CSS load when
// you first navigate to it.
import { signal } from '@preact/signals';
import { useEffect, useState } from 'preact/hooks';
import type { ComponentType } from 'preact';
import { loadRouteCss } from './ui/cssloader.js';
import { t } from './i18n.js';

export const BASE = '/v2/';

/** Hub id → its lazy import. import() is what esbuild splits into a chunk. */
const HUBS: Record<string, () => Promise<{ default: ComponentType }>> = {
  pulse: () => import('./views/pulse.js'),
  spend: () => import('./views/spend.js'),
  levers: () => import('./views/levers.js'),
  rollouts: () => import('./views/rollouts.js'),
  fleet: () => import('./views/fleet.js'),
  trust: () => import('./views/trust.js'),
  org: () => import('./views/org.js'),
  // Dev-only ui-kit gallery (W1). A real route so /v2/kit resolves, but kept OUT
  // of HUB_ORDER below so it never appears in the loop nav.
  kit: () => import('./views/kit.js'),
};

export const HUB_ORDER = ['pulse', 'spend', 'levers', 'rollouts', 'fleet', 'trust', 'org'] as const;

/** Map a URL path to a hub id. /v2/ (or /v2) is Pulse; /v2/<hub> is that hub;
 *  anything unknown falls back to Pulse (the command deck). */
export function hubFromPath(pathname: string): string {
  const rest = pathname.replace(/^\/v2\/?/, '').replace(/\/.*$/, '');
  return rest && HUBS[rest] ? rest : 'pulse';
}

export const route = signal<string>(hubFromPath(location.pathname));

/** Navigate to a hub via the History API (no full reload). */
export function navigate(hub: string): void {
  const path = hub === 'pulse' ? BASE : `${BASE}${hub}`;
  if (location.pathname !== path) history.pushState(null, '', path);
  route.value = hub;
}

// Back/forward re-syncs the signal.
addEventListener('popstate', () => {
  route.value = hubFromPath(location.pathname);
});

/** Resolve the current hub's chunk (and its CSS) and render it. A tiny inline
 *  fallback covers the first async tick; there is no spinner flash for a warm
 *  chunk (import() resolves synchronously once cached). */
export function Outlet() {
  const hub = route.value;
  const [View, setView] = useState<ComponentType | null>(null);
  const [stale, setStale] = useState(false);

  useEffect(() => {
    let live = true;
    setView(null);
    setStale(false);
    Promise.all([loadRouteCss(hub), HUBS[hub]()])
      .then(([, mod]) => {
        if (live) setView(() => mod.default);
      })
      .catch(() => {
        // The server rebuilt and re-hashed the chunks under an open tab, so this
        // import() 404s. The hub used to render BLANK — no error, no hint, nothing.
        // Say what happened and offer the one action that fixes it.
        if (live) setStale(true);
      });
    return () => {
      live = false;
    };
  }, [hub]);

  if (stale) {
    return (
      <main class="hub" role="alert">
        <div class="stale-chunk">
          <h1>{t('app.stale.title')}</h1>
          <p>{t('app.stale.body')}</p>
          <button type="button" class="btn-accent" onClick={() => location.reload()}>{t('app.stale.reload')}</button>
        </div>
      </main>
    );
  }
  if (!View) return <main class="hub" aria-busy="true" />;
  return <View />;
}
