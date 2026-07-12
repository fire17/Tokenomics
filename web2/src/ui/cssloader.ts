// Per-route CSS split loader (FRONTEND-V2-DESIGN.md §5-W0, board #6).
//
// Only the shell + tokens CSS (main.css) is on the first-paint critical path.
// Each hub's CSS is a SEPARATE esbuild entry point emitted to dist/<hub>.css
// (web2.go) and is injected here on first navigation to that hub — so a hub's
// styling never weighs on any other hub's first paint. This permanently kills the
// single-bundle CSS budget wall.
//
// Why hand-rolled and not esbuild's built-in CSS code-splitting: that duplicates
// shared rules into every chunk. Keeping route CSS as standalone entry files the
// JS never imports (so nothing bundles them) and injecting <link> on demand keeps
// each sheet loaded exactly once, with browser-native caching.

const BASE = '/v2/';
const injected = new Map<string, Promise<void>>();

/** Ensure the CSS for `hub` is present in <head>, exactly once. Resolves when the
 *  sheet has loaded (or immediately if already injected). A missing/failed sheet
 *  never blocks the view render — the hub degrades to the shell tokens. */
export function loadRouteCss(hub: string): Promise<void> {
  const existing = injected.get(hub);
  if (existing) return existing;
  const p = new Promise<void>((resolve) => {
    const link = document.createElement('link');
    link.rel = 'stylesheet';
    link.href = `${BASE}dist/${hub}.css`;
    link.dataset.route = hub;
    link.onload = () => resolve();
    link.onerror = () => resolve();
    document.head.appendChild(link);
  });
  injected.set(hub, p);
  return p;
}
