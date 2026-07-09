// App root: session bootstrap, offline-cache hydration, and the ONLY health
// probe hook the app has — focus/visibilitychange (SPA-027). There is no
// polling timer anywhere in the SPA: SSE is the single live channel (P23).
import { Shell } from './shell.jsx';
import { Router } from './router.jsx';
import { ErrorBoundary } from './components/errorboundary.jsx';
import { initSession } from './session.jsx';
import { fleetEtag, loadCachedFleet } from './store.jsx';
import { checkHealthz } from './api.js';

let booted = false;

function boot(): void {
  if (booted || typeof window === 'undefined') return;
  booted = true;

  // Hydrate the last-synced fleet from localStorage so the app renders even
  // when the server is unreachable (SPA-018).
  fleetEtag.value = loadCachedFleet();

  void initSession();

  // Health is checked ONLY on focus/visibility regain — never on a timer
  // (SPA-027). An idle, unfocused tab issues zero periodic requests.
  window.addEventListener('focus', () => void checkHealthz());
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') void checkHealthz();
  });
}

boot();

export function App() {
  return (
    <Shell>
      <ErrorBoundary>
        <Router />
      </ErrorBoundary>
    </Shell>
  );
}
