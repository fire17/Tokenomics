// Thin typed client (FRONTEND-V2-DESIGN.md §1). v2 reuses the generated operation
// registry + DTO types from the v1 SPA (web/src/api.gen.ts) — one source of truth
// for the wire shapes; no second copy to drift. In W0 no v2 hub is wired to a live
// route (see wired.ts), so this is just the fetch seam the hub lanes bind against.
import { signal } from '@preact/signals';
import { API_OPERATIONS, type ApiOperationId } from '../../web/src/api.gen.js';

export { API_OPERATIONS };
export type { ApiOperationId };

/** The session died (any 401 from the admin plane). The chrome shows ONE re-auth
 *  banner instead of every panel independently saying "sign in as an admin" while
 *  offering no way to actually do it. */
export const sessionExpired = signal(false);

/** GET a same-origin JSON endpoint. Sends the session cookie; rejects on non-2xx
 *  so callers surface a real error state (never a silent false-empty). */
export async function apiGet<T>(path: string, signal?: AbortSignal): Promise<T> {
  const res = await fetch(path, {
    credentials: 'same-origin',
    headers: { accept: 'application/json' },
    signal,
  });
  if (res.status === 401) sessionExpired.value = true;
  if (res.ok) sessionExpired.value = false;
  if (!res.ok) throw new Error(`${res.status} ${res.statusText} for ${path}`);
  return res.json() as Promise<T>;
}

/** The authenticated principal (GET /v1/me): identity, role, its capability set,
 *  and the double-submit CSRF token every mutation must echo. */
export interface Me {
  sub: string;
  email?: string;
  role: string;
  capabilities: string[];
  csrf_token?: string;
  break_glass?: boolean;
}

let cachedMe: Me | null = null;

/** Fetch (and cache) the current principal. Pass force to bypass the cache after a
 *  login/role change. Throws on 401 so a caller can gate to a signed-out state. */
export async function getMe(force = false): Promise<Me> {
  if (cachedMe && !force) return cachedMe;
  cachedMe = await apiGet<Me>('/v1/me');
  return cachedMe;
}

export function can(me: Me | null, cap: string): boolean {
  return !!me && me.capabilities.includes(cap);
}

/** POST/PUT/DELETE a same-origin JSON endpoint with the admin-plane mutation
 *  headers: the double-submit X-CSRF-Token (from /v1/me) plus a unique
 *  Idempotency-Key. A stale-token 403 refreshes the CSRF once and retries.
 *  ponytail: Idempotency-Key uses crypto.randomUUID() — the server only requires a
 *  unique non-empty key (idempotency.go), so no ULID lib is pulled in. */
export async function apiMutate<T>(method: 'POST' | 'PUT' | 'DELETE', path: string, body?: unknown): Promise<T> {
  const send = async () => {
    const me = await getMe();
    return fetch(path, {
      method,
      credentials: 'same-origin',
      headers: {
        'content-type': 'application/json',
        accept: 'application/json',
        'X-CSRF-Token': me.csrf_token ?? '',
        'Idempotency-Key': crypto.randomUUID(),
      },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  };
  let res = await send();
  if (res.status === 401) sessionExpired.value = true;
  if (res.status === 403) {
    await getMe(true); // refresh a possibly-stale CSRF token, then retry once
    res = await send();
  }
  if (!res.ok) throw new Error(`${res.status} ${res.statusText} for ${method} ${path}`);
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

// ---- the honest panel state (board #20) -------------------------------------
//
// Six panels are BUILT against routes whose handlers are still landing (they return
// 501 "not implemented yet (<LANE>)"). A panel must never invent values to fill that
// gap — and it must not pretend a 501 is a crash either. This is the one seam every
// such panel renders from:
//
//   loading  → the fetch is in flight
//   ready    → REAL server data, rendered verbatim
//   pending  → the route exists, the handler is landing (501) — say which lane
//   error    → anything else, with the status (never a silent false-empty)
//
// The panel keeps its PreviewPill until the handler lands and the registry flips.
export type PanelState<T> =
  | { kind: 'loading' }
  | { kind: 'ready'; data: T }
  | { kind: 'pending'; lane: string }
  | { kind: 'error'; status: number };

/** The lane name the server stamps into a 501 body: "not implemented yet (W-ORG)". */
function laneOf(body: string): string {
  const m = /not implemented yet \(([^)]+)\)/.exec(body);
  return m ? m[1] : '';
}

/** GET a route that may not be implemented yet. A 501 is a FIRST-CLASS state, not an
 *  error: the panel says "this is landing", shows nothing it does not have, and keeps
 *  its preview pill. Never throws — the caller renders one of the four states. */
export async function apiGetPanel<T>(path: string, signal?: AbortSignal): Promise<PanelState<T>> {
  let res: Response;
  try {
    res = await fetch(path, { credentials: 'same-origin', headers: { accept: 'application/json' }, signal });
  } catch {
    return { kind: 'error', status: 0 };
  }
  if (res.status === 401) sessionExpired.value = true;
  if (res.status === 501) return { kind: 'pending', lane: laneOf(await res.text()) };
  if (!res.ok) return { kind: 'error', status: res.status };
  try {
    return { kind: 'ready', data: (await res.json()) as T };
  } catch {
    return { kind: 'error', status: res.status };
  }
}

/** POST/PUT to a route that may not be implemented yet. Same contract as apiGetPanel:
 *  a 501 is reported honestly and NOTHING is claimed to have happened. This is the
 *  seam that keeps a control from lying — a button that cannot act must SAY so. */
export async function apiMutatePanel<T>(method: 'POST' | 'PUT' | 'DELETE', path: string, body?: unknown): Promise<PanelState<T>> {
  const me = await getMe().catch(() => null);
  let res: Response;
  try {
    res = await fetch(path, {
      method,
      credentials: 'same-origin',
      headers: {
        'content-type': 'application/json',
        accept: 'application/json',
        'X-CSRF-Token': me?.csrf_token ?? '',
        'Idempotency-Key': crypto.randomUUID(),
      },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    return { kind: 'error', status: 0 };
  }
  if (res.status === 401) sessionExpired.value = true;
  if (res.status === 501) return { kind: 'pending', lane: laneOf(await res.text()) };
  if (!res.ok) return { kind: 'error', status: res.status };
  const text = await res.text();
  return { kind: 'ready', data: (text ? JSON.parse(text) : undefined) as T };
}
