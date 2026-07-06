// Session + RBAC state. The role/capability set is read from what the spine
// ships at GET /v1/me — and every gated action is ALSO enforced server-side
// (capability checks in the handlers), so hiding here is UX, not security.
import { signal } from '@preact/signals';

export interface Session {
  sub: string;
  email?: string;
  role: 'owner' | 'admin' | 'team-admin' | 'approver' | 'auditor' | 'viewer' | string;
  capabilities: string[];
  csrf_token?: string;
  break_glass?: boolean;
}

export const sessionState = signal<Session | null>(null);
export const authLoading = signal(true);
export const authError = signal('');

// csrfToken holds the per-session double-submit token obtained from /v1/me.
// Every mutation carries it as X-CSRF-Token; reads and SSE never do (SPA-016).
export let csrfToken = '';

/** can reports whether the signed-in principal holds a capability. */
export function can(cap: string): boolean {
  const s = sessionState.value;
  return !!s && s.capabilities.includes(cap);
}

/** initSession resolves the cookie session via GET /v1/me. A 401 is a normal
 * signed-out state (the login view renders); it never redirect-loops. */
export async function initSession(): Promise<void> {
  authLoading.value = true;
  try {
    const resp = await fetch('/v1/me', {
      credentials: 'include',
      headers: { Accept: 'application/json' },
    });
    if (resp.status === 401) {
      sessionState.value = null;
      return;
    }
    if (!resp.ok) {
      authError.value = `auth check failed: ${resp.status}`;
      sessionState.value = null;
      return;
    }
    const me = (await resp.json()) as Session;
    csrfToken = me.csrf_token || '';
    sessionState.value = me;
  } catch (e) {
    authError.value = `auth check failed: ${e}`;
    sessionState.value = null;
  } finally {
    authLoading.value = false;
  }
}

// ---- mid-session role refresh (VAL-SPA-014) ---------------------------------

// REFRESH_DEBOUNCE_MS bounds how often a 403 burst can re-hit /v1/me.
export const REFRESH_DEBOUNCE_MS = 1500;

let refreshInFlight: Promise<void> | null = null;
let lastRefreshAt = 0;

/** refreshSession re-reads GET /v1/me to pick up a mid-session role/capability
 * change (e.g. after a mutation 403 because the server demoted the principal),
 * WITHOUT flipping the app into the boot loading state. Concurrent calls are
 * COALESCED into a single in-flight request, and rapid repeats are debounced —
 * so a burst of 403s triggers exactly ONE /v1/me refetch (VAL-SPA-014). Uses raw
 * fetch (not apiFetch) so it can never recurse through the 403 hook. */
export async function refreshSession(): Promise<void> {
  if (refreshInFlight) return refreshInFlight;
  if (lastRefreshAt !== 0 && Date.now() - lastRefreshAt < REFRESH_DEBOUNCE_MS) {
    return;
  }
  refreshInFlight = (async () => {
    try {
      const resp = await fetch('/v1/me', {
        credentials: 'include',
        headers: { Accept: 'application/json' },
      });
      if (resp.status === 401) {
        // Signed out mid-session: drop to the login view.
        sessionState.value = null;
        return;
      }
      if (!resp.ok) {
        // Transient failure is NOT a role change — keep the current session.
        return;
      }
      const me = (await resp.json()) as Session;
      csrfToken = me.csrf_token || '';
      sessionState.value = me;
    } catch {
      // Network failure: leave the existing session in place (offline is normal).
    } finally {
      lastRefreshAt = Date.now();
      refreshInFlight = null;
    }
  })();
  return refreshInFlight;
}

/** login starts the OIDC Auth-Code+PKCE flow on the spine (SSO). */
export function login(): void {
  window.location.href = '/v1/auth/login';
}

/** logout destroys the session server-side, then reloads into the login view. */
export async function logout(): Promise<void> {
  try {
    await fetch('/v1/auth/logout', {
      method: 'POST',
      credentials: 'include',
      headers: { 'X-CSRF-Token': csrfToken, Accept: 'application/json' },
    });
  } finally {
    window.location.href = '/';
  }
}
