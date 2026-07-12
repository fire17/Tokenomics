// Thin typed client (FRONTEND-V2-DESIGN.md §1). v2 reuses the generated operation
// registry + DTO types from the v1 SPA (web/src/api.gen.ts) — one source of truth
// for the wire shapes; no second copy to drift. In W0 no v2 hub is wired to a live
// route (see wired.ts), so this is just the fetch seam the hub lanes bind against.
import { API_OPERATIONS, type ApiOperationId } from '../../web/src/api.gen.js';

export { API_OPERATIONS };
export type { ApiOperationId };

/** GET a same-origin JSON endpoint. Sends the session cookie; rejects on non-2xx
 *  so callers surface a real error state (never a silent false-empty). */
export async function apiGet<T>(path: string, signal?: AbortSignal): Promise<T> {
  const res = await fetch(path, {
    credentials: 'same-origin',
    headers: { accept: 'application/json' },
    signal,
  });
  if (!res.ok) throw new Error(`${res.status} ${res.statusText} for ${path}`);
  return res.json() as Promise<T>;
}
