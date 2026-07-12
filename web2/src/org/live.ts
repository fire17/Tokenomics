// Org hub — LIVE admin plane. GET /v1/admins (CapManageAdmins ⇒ Owner-only) plus
// the CSRF-guarded role/teams mutations. A 403 is surfaced honestly (the caller is
// not an owner) and the permission matrix — public policy — still renders. Figures
// verbatim; no client recompute.
import { apiMutate } from '../api.js';

export interface Admin {
  sub: string;
  email?: string;
  role: string;
  teams?: string[]; // delegated team scope; "*" ⇒ fleet
  created_at: string;
}

export type AdminsState =
  | { kind: 'loading' }
  | { kind: 'error'; status: number }
  | { kind: 'ok'; items: Admin[] };

export async function fetchAdmins(signal?: AbortSignal): Promise<AdminsState> {
  let res: Response;
  try {
    res = await fetch('/v1/admins', { credentials: 'same-origin', headers: { accept: 'application/json' }, signal });
  } catch (e) {
    if ((e as { name?: string }).name === 'AbortError') throw e;
    return { kind: 'error', status: 0 };
  }
  if (!res.ok) return { kind: 'error', status: res.status };
  const j = (await res.json()) as { admins: Admin[] };
  return { kind: 'ok', items: j.admins ?? [] };
}

export const setAdminRole = (sub: string, role: string) =>
  apiMutate<{ sub: string; role: string }>('POST', `/v1/admins/${encodeURIComponent(sub)}/role`, { role });

export const setAdminTeams = (sub: string, teams: string[]) =>
  apiMutate<{ sub: string; teams: string[] }>('PUT', `/v1/admins/${encodeURIComponent(sub)}/teams`, { teams });
