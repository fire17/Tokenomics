package store

import (
	"context"
	"time"
)

// Org settings singleton (mission-003, VAL-ORG-*). The de-facto object the v2
// SPA's read-only org hub already spells out (web2/src/org/settings.tsx), with
// two DELIBERATE absences ruled in D-002:
//
//   - NO SSO client secret field exists on the type (FORK-7): the store snapshot
//     is plaintext JSON on disk, so a secret field would sit unencrypted even if
//     never echoed. SSO is a config STUB — provider/issuer/client_id only.
//   - NO audit_days retention field exists (FORK-6): the audit chain is the one
//     intentionally-unbounded, tamper-evident store; purging it would break the
//     hash chain and invalidate every receipt anchor. The field is NOT SERVED.
//
// Every served field must be enforced by something (VAL-ORG-001): retention
// drives the real sweeper windows (server retention sweeper + MessageDB.maxAge),
// defaults drive enroll/provision behavior (VAL-TEAM-006 / VAL-ORG-004).
//
// Scaffolded by W-FOUND (type + accessor, so W-FLEET-SCOPE reads DefaultTeam at
// enroll without depending on W-ORG's routes); W-ORG owns the routes, the
// four-eyes sensitive-mutation flow, and the settings→setter wiring.

// OrgSSO is the SSO config stub — NO client secret, by ruling (FORK-7).
type OrgSSO struct {
	Provider string `json:"provider,omitempty"`
	Issuer   string `json:"issuer,omitempty"`
	ClientID string `json:"client_id,omitempty"`
}

// OrgBranding mirrors the SPA Tenant shape ({id,name,accent,ink}).
type OrgBranding struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name,omitempty"`
	Accent string `json:"accent,omitempty"`
	Ink    string `json:"ink,omitempty"`
}

// OrgRetention carries the two REAL retention knobs, in days. UsageDays purges
// whole REPORT rows (the rows carry the usage — PurgeExpired deletes m.reports),
// which the API docs state honestly (VAL-ORG-001). MessagesDays governs the
// MessageDB rolling window (VAL-ORG-005B). 0 means "default" (90d). audit_days
// is deliberately absent (FORK-6).
type OrgRetention struct {
	UsageDays    int `json:"usage_days,omitempty"`
	MessagesDays int `json:"messages_days,omitempty"`
}

// OrgDefaults are the org-wide defaults that take real effect (VAL-ORG-004):
// DefaultRole for a newly-provisioned admin, DefaultPolicy (config id) and
// DefaultTeam (team id, consumed at enroll by VAL-TEAM-006), UsageSharing as the
// consent default a new device STARTS from — never a grant the device did not
// consent to.
type OrgDefaults struct {
	DefaultRole   string `json:"default_role,omitempty"`
	DefaultPolicy string `json:"default_policy,omitempty"`
	DefaultTeam   string `json:"default_team,omitempty"`
	UsageSharing  bool   `json:"usage_sharing,omitempty"`
}

// OrgSettings is the persisted org-settings singleton.
type OrgSettings struct {
	SSO       OrgSSO       `json:"sso,omitempty"`
	Branding  OrgBranding  `json:"branding,omitempty"`
	Retention OrgRetention `json:"retention,omitempty"`
	Defaults  OrgDefaults  `json:"defaults,omitempty"`
	UpdatedBy string       `json:"updated_by,omitempty"`
	UpdatedAt time.Time    `json:"updated_at,omitempty"`
}

// DefaultOrgSettings are the documented fresh-server defaults (VAL-ORG-001: a
// fresh server returns these, never an empty object): 90-day retention on both
// windows (the historic MaxAge), viewer as the provision default, usage sharing
// OFF (consent-first).
func DefaultOrgSettings() OrgSettings {
	return OrgSettings{
		Retention: OrgRetention{UsageDays: 90, MessagesDays: 90},
		Defaults:  OrgDefaults{DefaultRole: string(RoleViewer), UsageSharing: false},
	}
}

// OrgSettings returns the org settings singleton, or DefaultOrgSettings() when
// none has been stored yet.
func (m *Memory) OrgSettings(ctx context.Context) (OrgSettings, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.orgSettings == nil {
		return DefaultOrgSettings(), nil
	}
	return *m.orgSettings, nil
}

// SetOrgSettings replaces the org settings singleton. UpdatedAt defaults to now.
// Validation (branding contrast, sensitive-set four-eyes, retention bounds) is
// the handler lane's; the store persists what the gated write hands it.
func (m *Memory) SetOrgSettings(ctx context.Context, s OrgSettings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s.UpdatedAt.IsZero() {
		s.UpdatedAt = m.now()
	}
	m.orgSettings = &s
	return nil
}
