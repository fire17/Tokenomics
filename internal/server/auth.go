package server

import (
	"net/http"
	"strings"

	"tokenomics/internal/store"
)

// Role is an RBAC role — a named capability bundle (DESIGN §7). v1 ships the six
// fixed roles; custom roles / fine-grained caps are the SEAM-RBAC deferral. The
// type lives in internal/store with the Admin row it is persisted on
// (SEAM-STORE); this alias keeps the server plane's naming, and the
// role→capability policy (roleCaps below) stays a server concern.
type Role = store.Role

// The six fixed RBAC roles v1 ships (DESIGN §7), relayed from internal/store.
const (
	RoleOwner     = store.RoleOwner
	RoleAdmin     = store.RoleAdmin
	RoleTeamAdmin = store.RoleTeamAdmin
	RoleApprover  = store.RoleApprover
	RoleAuditor   = store.RoleAuditor
	RoleViewer    = store.RoleViewer
)

// Capability is a fine-grained permission. Roles map to capability sets; every
// admin route checks Principal.Can(cap) server-side (DESIGN §7).
type Capability string

// The fine-grained capabilities roles map onto (DESIGN §7).
const (
	CapReadFleet        Capability = "read_fleet"         // fleet aggregates, version histogram, inventory
	CapReadSkillContent Capability = "read_skill_content" // GET /v1/skills/{sha} — EXCLUDED from Auditor
	CapConfigWrite      Capability = "config_write"       // configs CRUD, suggestion accept/reject
	CapSetOrgDefault    Capability = "set_org_default"    // PUT/DELETE org default (four-eyes)
	CapDeploy           Capability = "deploy"
	CapReleasePublish   Capability = "release_publish"
	CapFreeze           Capability = "freeze"
	CapApprove          Capability = "approve"       // four-eyes co-sign
	CapReadAudit        Capability = "read_audit"    // auditor aggregate/compliance log
	CapReadReleases     Capability = "read_releases" // GET /v1/releases/{v}
	CapManageAdmins     Capability = "manage_admins"
	CapManageConsent    Capability = "manage_consent" // POST /v1/consent (admin revoke = forced opt-out; never grant)
	CapMessageDev       Capability = "message_dev"    // POST /v1/threads/{id} — admin→dev chat send (§D bidirectional); EXCLUDED from Auditor/Viewer
)

// roleCaps maps each role to its capability set (DESIGN §7 table). Auditor
// deliberately lacks CapReadSkillContent — the PII/skill-content carve-out is a
// server-side authz decision, not an SPA concern (VAL-SRV-006).
var roleCaps = map[Role]map[Capability]bool{
	RoleOwner: allCaps(),
	RoleAdmin: capSet(
		CapReadFleet, CapReadSkillContent, CapConfigWrite, CapSetOrgDefault,
		CapDeploy, CapReleasePublish, CapFreeze, CapApprove, CapReadReleases, CapReadAudit,
		CapManageConsent, CapMessageDev,
	),
	RoleTeamAdmin: capSet(CapReadFleet, CapConfigWrite, CapDeploy, CapReadReleases, CapMessageDev),
	RoleApprover:  capSet(CapReadFleet, CapApprove, CapReadReleases),
	// Auditor: aggregate/compliance read ONLY — NO skill content, NO per-dev PII.
	RoleAuditor: capSet(CapReadFleet, CapReadAudit, CapReadReleases),
	RoleViewer:  capSet(CapReadFleet, CapReadReleases),
}

func capSet(caps ...Capability) map[Capability]bool {
	m := make(map[Capability]bool, len(caps))
	for _, c := range caps {
		m[c] = true
	}
	return m
}

func allCaps() map[Capability]bool {
	return capSet(
		CapReadFleet, CapReadSkillContent, CapConfigWrite, CapSetOrgDefault,
		CapDeploy, CapReleasePublish, CapFreeze, CapApprove, CapReadAudit,
		CapReadReleases, CapManageAdmins, CapManageConsent, CapMessageDev,
	)
}

// Principal is an authenticated caller (DESIGN §5). Authenticated=false is an
// anonymous request (only /v1/healthz is reachable). Sub is the stable identity
// used for four-eyes distinctness (approved_by ≠ approved2_by).
type Principal struct {
	Sub           string
	Email         string
	Role          Role
	Teams         []string
	OrgID         string
	Authenticated bool
}

// Can reports whether the principal's role grants cap. An unauthenticated
// principal has no capabilities. Can is role-only by design — it governs the
// non-scoped routes; target-scoped decisions layer team membership on top via
// CanTarget.
func (p Principal) Can(cap Capability) bool {
	if !p.Authenticated {
		return false
	}
	return roleCaps[p.Role][cap]
}

// CanTarget reports whether the principal may exercise cap against a specific
// deploy target — the team-scoping check (GAP-005, VAL-RBAC-005). The principal
// must hold cap AND, unless it has fleet scope, the target must name a team it
// administers ("team:<id>", id ∈ Teams). This is how Teams participates in
// authorization: the delegated tiers (TeamAdmin/Approver) are bound to their
// Teams, while the org-level roles retain fleet reach.
//
// The fleet-wide "*" target is never authorized here — it is the blast-radius op
// gated by the distinct-approver four-eyes path (VAL-RBAC-003/004), not by team
// membership. A bare/dev target for a team-scoped principal fails closed.
func (p Principal) CanTarget(cap Capability, target string) bool {
	if !p.Can(cap) {
		return false
	}
	if p.hasFleetScope() {
		return true
	}
	id, ok := strings.CutPrefix(target, "team:")
	if !ok || id == "" {
		return false
	}
	for _, t := range p.Teams {
		if t == id {
			return true
		}
	}
	return false
}

// hasFleetScope reports whether the principal acts org-wide rather than within a
// bounded set of teams: the org-level roles (Owner/Admin) always do, as does any
// principal granted the explicit "*" wildcard team. Team-scoped roles
// (TeamAdmin/Approver) are otherwise confined to their Teams (CanTarget).
func (p Principal) hasFleetScope() bool {
	if p.Role == RoleOwner || p.Role == RoleAdmin {
		return true
	}
	for _, t := range p.Teams {
		if t == "*" {
			return true
		}
	}
	return false
}

// Authenticator resolves a Principal from a request. It is the SEAM-AUTH
// injection point: real OIDC-Auth-Code+PKCE / mTLS is the adjacent spine-security
// track (an explicit non-goal here). ok=false means anonymous.
type Authenticator interface {
	Authenticate(r *http.Request) (Principal, bool)
}

// AuthFunc adapts a function to Authenticator.
type AuthFunc func(r *http.Request) (Principal, bool)

// Authenticate implements Authenticator.
func (f AuthFunc) Authenticate(r *http.Request) (Principal, bool) { return f(r) }

// AnonAuth authenticates nobody — the safe default when no admin authenticator
// is wired. Every admin route then returns 401. Only /v1/healthz is reachable.
var AnonAuth = AuthFunc(func(r *http.Request) (Principal, bool) { return Principal{}, false })

// HeaderAuth is the dev/test admin authenticator (SEAM-AUTH stand-in). It reads
// the principal from X-Dev-Sub / X-Dev-Role / X-Dev-Email headers so an HTTP
// transcript can authenticate an Admin/Auditor session against the real binary
// WITHOUT the real OIDC stack (which is the spine-security track). It is enabled
// only behind the binary's explicit --dev-auth flag; production wires a real
// OIDC Authenticator here. The RBAC decisions it feeds are the real ones.
var HeaderAuth = AuthFunc(func(r *http.Request) (Principal, bool) {
	sub := r.Header.Get("X-Dev-Sub")
	role := Role(strings.TrimSpace(r.Header.Get("X-Dev-Role")))
	if sub == "" || role == "" {
		return Principal{}, false
	}
	if _, ok := roleCaps[role]; !ok {
		return Principal{}, false
	}
	return Principal{
		Sub:           sub,
		Email:         r.Header.Get("X-Dev-Email"),
		Role:          role,
		OrgID:         "org-acme",
		Authenticated: true,
	}, true
})
