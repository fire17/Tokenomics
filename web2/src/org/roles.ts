// The RBAC policy mirror (Org §2.7). This is a DISPLAY copy of the server's fixed
// role→capability table (internal/server/auth.go `roleCaps`) so the permission
// matrix renders without a round-trip. ponytail: mirror of a fixed, public policy —
// the server is always the enforcement authority; this only visualizes it. Keep in
// lockstep with auth.go if the table ever changes.
export const ROLES = ['Owner', 'Admin', 'TeamAdmin', 'Approver', 'Auditor', 'Viewer'] as const;
export type RoleName = (typeof ROLES)[number];

export const CAPS = [
  'read_fleet', 'read_skill_content', 'config_write', 'set_org_default', 'deploy',
  'release_publish', 'freeze', 'approve', 'read_audit', 'read_releases',
  'manage_admins', 'manage_consent', 'message_dev',
] as const;
export type CapName = (typeof CAPS)[number];

const ALL = [...CAPS];

export const ROLE_CAPS: Record<RoleName, CapName[]> = {
  Owner: ALL,
  Admin: ['read_fleet', 'read_skill_content', 'config_write', 'set_org_default', 'deploy', 'release_publish', 'freeze', 'approve', 'read_audit', 'read_releases', 'manage_consent', 'message_dev'],
  TeamAdmin: ['read_fleet', 'config_write', 'deploy', 'read_releases', 'message_dev'],
  Approver: ['read_fleet', 'approve', 'read_releases'],
  Auditor: ['read_fleet', 'read_audit', 'read_releases'],
  Viewer: ['read_fleet', 'read_releases'],
};

export const roleHasCap = (role: string, cap: CapName): boolean => (ROLE_CAPS[role as RoleName] ?? []).includes(cap);

/** Team-scoped roles act only within their assigned teams; Owner/Admin are fleet. */
export const isTeamScoped = (role: string): boolean => role === 'TeamAdmin' || role === 'Approver';
