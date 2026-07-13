package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// OpOrgSettingsSet is the four-eyes op kind for a SENSITIVE org-settings mutation
// (sso / retention / defaults). Like OpOrgDefaultSet it parks PENDING and only
// takes effect once a DISTINCT approver co-signs — its effect is applied in
// applyOpLocked (memory.go) via applyOrgSettingsLocked below (mission-003,
// VAL-ORG-002/003). The non-sensitive branding half is applied directly by the
// PUT handler and never rides an approval.
const OpOrgSettingsSet = "org-settings-set"

// ErrNotRequester is returned when someone other than a pending approval's
// original requester tries to cancel it. The requester-cancel path is gated on
// approved_by == me.sub; a non-requester is refused (VAL-CANCEL-001). Handlers
// map it to 403.
var ErrNotRequester = errors.New("store: only the requester may cancel this approval")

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

// pendingOrgSettings is the SENSITIVE-section delta a four-eyes approval carries
// in its Payload["settings"] (JSON). Only the sections a PUT actually touched are
// non-nil, so the co-sign merges the delta onto the CURRENT settings and never
// clobbers a branding change that landed directly in between (VAL-ORG-002/003).
// It deliberately has NO branding (that is the non-sensitive, apply-directly
// half) and NO sso client-secret field (FORK-7, VAL-ORG-006).
type pendingOrgSettings struct {
	SSO       *OrgSSO       `json:"sso,omitempty"`
	Retention *OrgRetention `json:"retention,omitempty"`
	Defaults  *OrgDefaults  `json:"defaults,omitempty"`
}

// MarshalPendingOrgSettings encodes the sensitive-section delta a PUT parked
// behind four-eyes so applyOrgSettingsLocked can replay it on co-sign. It is the
// server lane's single entry point for building the approval payload — keeping
// the payload grammar in one place beside the applier that reads it.
func MarshalPendingOrgSettings(sso *OrgSSO, retention *OrgRetention, defaults *OrgDefaults) (string, error) {
	b, err := json.Marshal(pendingOrgSettings{SSO: sso, Retention: retention, Defaults: defaults})
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// applyOrgSettingsLocked replays a co-signed sensitive-settings delta onto the
// current singleton. Caller (applyOpLocked, memory.go) HOLDS m.mu, so it touches
// m.orgSettings directly and never re-locks. It merges section-by-section: a nil
// section leaves the current value untouched (so a retention-only approval does
// not wipe a separately-set default_role). UpdatedBy is the INITIATOR (a.ApprovedBy
// at apply time; Approved2By is not stamped until ResolveApproval returns).
func (m *Memory) applyOrgSettingsLocked(a *Approval) error {
	var delta pendingOrgSettings
	if raw := a.Payload["settings"]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &delta); err != nil {
			return err
		}
	}
	cur := DefaultOrgSettings()
	if m.orgSettings != nil {
		cur = *m.orgSettings
	}
	if delta.SSO != nil {
		cur.SSO = *delta.SSO
	}
	if delta.Retention != nil {
		cur.Retention = *delta.Retention
	}
	if delta.Defaults != nil {
		cur.Defaults = *delta.Defaults
	}
	cur.UpdatedBy = a.ApprovedBy
	cur.UpdatedAt = m.now()
	m.orgSettings = &cur
	return nil
}

// CancelApproval WITHDRAWS a pending four-eyes approval at its original
// requester's request (approved_by == requester). It NEVER applies the underlying
// op — cancel is not a four-eyes bypass (VAL-CANCEL-001). Errors, in precedence:
// ErrNotFound (unknown id), ErrNotRequester (a non-requester → 403), then honest
// 4xx on a non-pending (ErrAlreadyResolved) or expired (ErrApprovalExpired)
// approval. On success the approval moves to state="cancelled" and is gone from
// the pending queue.
func (m *Memory) CancelApproval(ctx context.Context, id, requester string) (Approval, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.approvals[id]
	if !ok {
		return Approval{}, ErrNotFound
	}
	if a.ApprovedBy != requester {
		return *a, ErrNotRequester
	}
	if a.State != "pending" {
		return *a, ErrAlreadyResolved
	}
	if !a.ExpiresAt.IsZero() && m.now().After(a.ExpiresAt) {
		return *a, ErrApprovalExpired
	}
	a.State = "cancelled"
	return *a, nil
}
