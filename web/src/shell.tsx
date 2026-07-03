import { h } from 'preact';
import { signal, effect } from '@preact/signals';
import { sessionState, loadingState, errorState } from './app.jsx';

// Initialize auth on mount
initAuth();

export function Shell({ children }: { children: any }) {
  const session = sessionState.value;
  const loading = loadingState.value;
  const error = errorState.value;

  if (loading) {
    return <div class="app-loading">Loading...</div>;
  }

  if (!session) {
    return (
      <div class="app-auth">
        <div class="auth-box">
          <h1>Tokenomics Admin</h1>
          <p>Redirecting to login...</p>
        </div>
      </div>
    );
  }

  const isViewer = session.role === 'viewer';

  return (
    <div class="app-shell">
      <header class="app-header">
        <h1>Tokenomics Admin</h1>
        <nav class="app-nav">
          <a href="/">Fleet</a>
          <a href="/configs">Configs</a>
          {!isViewer && <a href="/assign">Assign</a>}
          <a href="/audit">Audit</a>
          <span class="user-info">{session.subject} ({session.role})</span>
        </nav>
      </header>
      {error && <div class="app-error">{error}</div>}
      <main class="app-main">
        {children}
      </main>
    </div>
  );
}

let authInitialized = false;

function initAuth() {
  if (authInitialized || typeof window === 'undefined') return;
  authInitialized = true;

  checkAuth();
}

async function checkAuth() {
  try {
    const resp = await fetch('/v1/me', { credentials: 'include' });
    if (resp.status === 401) {
      // Redirect to home (spine OIDC will be set up there)
      window.location.href = '/';
      return;
    }
    if (resp.ok) {
      const session = await resp.json();
      sessionState.value = session;
      loadingState.value = false;
    } else {
      errorState.value = `Auth failed: ${resp.status}`;
      loadingState.value = false;
    }
  } catch (e) {
    errorState.value = `Auth error: ${e}`;
    loadingState.value = false;
  }
}
