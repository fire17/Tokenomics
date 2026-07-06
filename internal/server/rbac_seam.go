package server

import "context"

// SEAM-RBAC — the deferred 6-role capability DEPTH and team-scoping (D-2).
//
// v1 ships and ENFORCES an honest minimal role set: `admin`/`viewer` + four-eyes
// (approved_by ≠ approved2_by) + the read-only `auditor` privacy carve-out
// (Auditor lacks CapReadSkillContent). That is the whole of the active
// authorization machinery this track builds.
//
// The deeper delegated tiers — TeamAdmin, Approver, Owner — and per-team scoping
// are a SEAM behind the Role + Capability enum, pending the D-2 user decision
// (VAL-RBAC-005, ADR-S15). They are present as an ENUM + a swappable role
// provider, NOT as wired delegated-team enforcement:
//
//   - The Role/Capability enum (auth.go) already carries the full six roles and
//     their capability sets, so extending to delegated tiers is additive.
//   - RoleProvider below is the swappable seam the assignment calls for: v1 reads
//     roles from the AdminStore (StoreRoleProvider); an org that turns on the
//     delegated tiers swaps in a provider that consults `teams` — no route or
//     handler change. This is "no-op-extensible for extra roles".
//   - The Team table is the team-scoping seam: Principal already carries Teams,
//     and a Team row models the delegated-admin scope a TeamAdmin/Approver would
//     be bound to. NOTHING in v1 enforcement consults it yet — Principal.Can
//     ignores team membership — so it is an honest seam, not built machinery.

// Team is the team-scoping seam row (SEAM-RBAC). A future delegated-RBAC build
// binds a TeamAdmin/Approver's authority to the teams they administer; v1 route
// enforcement does NOT consult it. It exists so the model is extensible without a
// schema break, not because delegated-team RBAC is wired.
type Team struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Admins []string `json:"admins,omitempty"` // subs bound as TeamAdmin over this team (seam)
	DevIDs []string `json:"dev_ids,omitempty"`
}

// RoleProvider is the swappable role-provider seam (the "swappable role-provider"
// the assignment mandates). Given an authenticated subject it yields the role the
// server enforces. v1 wires StoreRoleProvider (roles from the AdminStore); the
// delegated-team build swaps in a provider that resolves a team-scoped role from
// the Team seam — with zero change to the route guards, which only ever ask
// Principal.Can(cap).
type RoleProvider interface {
	RoleFor(sub string) (Role, bool)
}

// StoreRoleProvider is the v1 RoleProvider: it reads the authoritative role from
// the AdminStore. It is the default the session authenticator already uses (via
// AdminStore.Admin); this named adapter makes the seam explicit and testable.
type StoreRoleProvider struct{ Admins AdminStore }

// RoleFor implements RoleProvider by consulting the admins table.
func (p StoreRoleProvider) RoleFor(sub string) (Role, bool) {
	if p.Admins == nil {
		return "", false
	}
	a, err := p.Admins.Admin(context.Background(), sub)
	if err != nil {
		return "", false
	}
	return a.Role, true
}
