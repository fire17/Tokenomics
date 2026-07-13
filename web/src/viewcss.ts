// Per-lazy-view CSS loader (VAL-SPA-002, board #6).
//
// The views are already code-split (lazyviews.tsx → one dynamic-import chunk each),
// but their CSS used to ride the single whole-file styles.css that main.tsx imports
// unconditionally — so the config editor's, deploy console's, simulator's, per-dev
// drill's, audit log's and skill viewer's styling all weighed on the FIRST PAINT of
// the fleet route, which never shows any of them.
//
// Each of those views' rules now lives in its own sheet (web/src/views/<view>.css),
// built by web.go as a standalone esbuild CSS entry that no JS imports — so it stays
// out of the entry bundle's static-import graph (and therefore out of
// dist/initial-manifest.json, the budget gate's input). This injects the sheet on
// first navigation to the view, exactly once.
//
// Hand-rolled + <link> rather than a CSS-in-JS runtime: zero new dependency (rule 8),
// browser-native caching, and CSP-clean (same-origin sheet, no inline style).

const injected = new Map<string, Promise<void>>();

/** Ensure the sheet for `view` is in <head>, exactly once. Resolves when it has
 *  loaded — or immediately if already present. A failed sheet NEVER blocks the view
 *  from rendering: the view degrades to the shared shell styling rather than showing
 *  nothing (a missing stylesheet must not become a missing page). */
export function loadViewCss(view: string): Promise<void> {
  const existing = injected.get(view);
  if (existing) return existing;
  const p = new Promise<void>((resolve) => {
    const link = document.createElement('link');
    link.rel = 'stylesheet';
    link.href = `/dist/${view}.css`;
    link.dataset.view = view;
    link.onload = () => resolve();
    link.onerror = () => resolve();
    document.head.appendChild(link);
  });
  injected.set(view, p);
  return p;
}
