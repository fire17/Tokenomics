package store

import (
	"context"
	"errors"
	"time"

	"tokenomics/internal/audit"
	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/wire"
)

// ErrNotFound is returned when a keyed lookup misses. Handlers map it to 404.
var ErrNotFound = errors.New("store: not found")

// ErrSelfApproval is returned when a four-eyes op's initiator tries to co-sign
// their own request (approved_by == approved2_by). Handlers map it to 409/403.
var ErrSelfApproval = errors.New("store: self-approval refused (four-eyes requires a distinct approver)")

// ErrAlreadyResolved is returned when an approval that is no longer pending is
// resolved again.
var ErrAlreadyResolved = errors.New("store: approval already resolved")

// ErrApprovalExpired is returned when a co-sign lands after the approval's
// ExpiresAt — a stale four-eyes request may not take effect. Handlers map it to
// 409 (the pending op is no longer actionable; re-initiate).
var ErrApprovalExpired = errors.New("store: approval expired")

// ApprovalTTL bounds how long a pending four-eyes approval stays co-signable,
// mirroring the enrollment-token ≤24h ceiling. A zero ExpiresAt (approvals
// constructed without one, e.g. in tests) means "no expiry" — migration-safe.
const ApprovalTTL = 24 * time.Hour

// Enrollment-token failure modes (VAL-ENROLL-002). Handlers map all of them to a
// 4xx so a caller cannot distinguish "wrong" from "expired/used" — the token is
// simply not honored.
var (
	// ErrTokenExpired is returned when an enrollment token is past its expiry.
	ErrTokenExpired = errors.New("store: enrollment token expired")
	// ErrTokenUsed is returned when a single-use token has already been burned.
	ErrTokenUsed = errors.New("store: enrollment token already used")
	// ErrTokenRevoked is returned when an admin revoked the token before use.
	ErrTokenRevoked = errors.New("store: enrollment token revoked")
	// ErrDenylisted is returned when a device cert serial is on the revocation
	// denylist (revoked devices cannot self-renew — ADR-S7).
	ErrDenylisted = errors.New("store: cert serial denylisted")
)

// Consent scope constants — the five telemetry tiers (mirrors wire.ReportScopes).
// A per-dev consent row gates whether a scope's fields may be surfaced.
const (
	ScopeInventory     = "inventory"
	ScopeEconomics     = "economics"
	ScopeUsage         = "usage"
	ScopeSkillsList    = "skills.list"
	ScopeSkillsContent = "skills.content"
)

// HarnessInfo is one detected harness on a device. Path is a NEVER-tier field
// (leaks the username) — it is stored for completeness but MUST never be
// surfaced by any /v1 response (RES-8; VAL-SRV-012).
type HarnessInfo struct {
	Name     string `json:"name"`
	Present  bool   `json:"present"`
	Version  string `json:"version"`
	AuthMode string `json:"auth_mode"`
	Plan     string `json:"plan"`
	Path     string `json:"-"` // NEVER surfaced — leaks username
}

// Dev is a device inventory row. hostname/agent_ver/cli_ver/os/arch are
// denormalized here for the fleet-view fast path (DESIGN §5). Hostname is
// inventory-consent-gated and never contains a username.
type Dev struct {
	DevID      string        `json:"dev_id"`
	Name       string        `json:"name"`
	TeamID     string        `json:"team_id,omitempty"`
	Tags       []string      `json:"tags,omitempty"` // admin-set device tags (VAL-SEG-001); written via SetDevTags
	OS         string        `json:"os"`
	Arch       string        `json:"arch"`
	Hostname   string        `json:"hostname,omitempty"` // inventory-consent-gated
	AgentVer   string        `json:"agent_ver"`
	CLIVer     string        `json:"cli_ver"`
	Status     string        `json:"status"`
	Harnesses  []HarnessInfo `json:"harnesses"`
	EnrolledAt time.Time     `json:"enrolled_at"`
	LastSeen   time.Time     `json:"last_seen"`
}

// Consent is a per-dev, per-scope grant. RevokedAt non-nil means the scope is no
// longer granted (forced opt-out or dev revoke). PurgeCompletedAt is the PROOF
// column (ADR-10, P18): when a revoke triggers the async purge of that scope's
// previously-collected data, the timestamp the purge finished is recorded here so
// erasure is proven, not assumed (CONSENT-005).
type Consent struct {
	DevID            string     `json:"dev_id"`
	Scope            string     `json:"scope"`
	GrantedAt        time.Time  `json:"granted_at"`
	RevokedAt        *time.Time `json:"revoked_at,omitempty"`
	PurgeCompletedAt *time.Time `json:"purge_completed_at,omitempty"`
}

// Granted reports whether the scope is currently in effect.
func (c Consent) Granted() bool { return c.RevokedAt == nil }

// UsageRow is one per-model usage sample carried by a report under the `usage`
// consent scope. The token counts mirror config.Usage so the server can DERIVE
// cost via config.CostUSD (PRIV-001) — cost is never sent by the agent and is not
// a ReportField. A UsageRow is stored only when the device grants `usage`, and is
// purged when `usage` is revoked.
type UsageRow struct {
	Model              string `json:"model"`
	InputTokens        int64  `json:"input_tokens"`
	OutputTokens       int64  `json:"output_tokens"`
	CacheReadTokens    int64  `json:"cache_read_tokens,omitempty"`
	CacheWrite5mTokens int64  `json:"cache_write_5m_tokens,omitempty"`
	CacheWrite1hTokens int64  `json:"cache_write_1h_tokens,omitempty"`
}

// ConfigRev is an immutable, content-addressed revision of a named config. Rev is
// the content hash of PolicyJSON. IsOrgDefault marks the single fleet-wide
// default rev. Draft marks an org-config-draft written by a suggestion accept
// (VAL-SRV-007) — a proposed rev not yet promoted to default.
type ConfigRev struct {
	ConfigID     string                   `json:"config_id"`
	Rev          string                   `json:"rev"`
	PolicyJSON   []byte                   `json:"policy_json,omitempty"`
	IsOrgDefault bool                     `json:"is_org_default"`
	Draft        bool                     `json:"draft,omitempty"`
	Rec          *registry.Recommendation `json:"rec,omitempty"` // populated for suggestion-accept drafts
	CreatedBy    string                   `json:"created_by,omitempty"`
	CreatedAt    time.Time                `json:"created_at"`
}

// Config is a named tokenomics config with its immutable rev chain.
type Config struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	CreatedBy string      `json:"created_by,omitempty"`
	Revs      []ConfigRev `json:"revs"`
}

// SkillRef is one entry in a device's skill ROSTER: name + content hash +
// harness + when last seen. It carries NO blob content (VAL-SRV-004).
type SkillRef struct {
	DevID   string    `json:"dev_id"`
	Name    string    `json:"name"`
	Harness string    `json:"harness"`
	SHA256  string    `json:"sha256"`
	SeenAt  time.Time `json:"seen_at"`
}

// Suggestion is a pending org-config suggestion (thread grammar
// suggestion:<slug>). accept writes an org-config-draft; reject records the
// rejection and writes no draft (VAL-SRV-007). Messaging only *emits* the
// kind:suggestion message; spine owns the accept/reject write (RES-19).
type Suggestion struct {
	ID       string                  `json:"id"`
	ThreadID string                  `json:"thread_id"` // suggestion:<slug>
	Rec      registry.Recommendation `json:"rec"`
	State    string                  `json:"state"` // pending|accepted|rejected
}

// Four-eyes op kinds — blast-radius operations that require a distinct second
// sign-off (DESIGN §7). approved_by ≠ approved2_by, both capable.
const (
	OpOrgDefaultSet   = "org-default-set"
	OpOrgDefaultClear = "org-default-clear"
	OpRelease         = "release"
	OpFreeze          = "freeze"
	OpRollback        = "rollback"
	OpKeyRotation     = "key-rotation"
	OpDeploy          = "deploy"
	// OpAssign is the four-eyes op created when a config is assigned fleet-wide
	// (target="*"). The assignment is stored PENDING and does not execute until a
	// distinct approver co-signs, which flips it to active (VAL-DEPLOY-003/004).
	OpAssign = "assignment"
)

// Approval is a pending or resolved four-eyes operation. The initiator is
// recorded in ApprovedBy; a distinct approver supplies Approved2By, and only
// then does the underlying op take effect (DESIGN §7).
type Approval struct {
	ID          string            `json:"id"`
	Kind        string            `json:"kind"`
	Target      string            `json:"target,omitempty"`
	ApprovedBy  string            `json:"approved_by"`            // initiator's OIDC sub
	Approved2By string            `json:"approved2_by,omitempty"` // distinct co-signer
	State       string            `json:"state"`                  // pending|approved|rejected
	Payload     map[string]string `json:"payload,omitempty"`
	CreatedAt   time.Time         `json:"created_at"`
	ExpiresAt   time.Time         `json:"expires_at,omitempty"` // co-sign deadline; zero = no expiry (ApprovalTTL)
}

// Release is a published release pointer. Sig is a ROOT-ed25519 signature over
// the canonical release identity (version|sha256|ring) — unforgeable by a server
// holding only the online sub-key (VAL-SRV-013). The actual self-update apply is
// the adjacent SC-track seam and is NOT built here.
type Release struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Sig     []byte `json:"sig"`
	Ring    string `json:"ring"`
}

// Report is an ingested per-dev central report, retained for the inventory/fleet
// surfaces and keyed by the natural key (DevID, GeneratedAt) (RES-11b). Fields is
// the flat, dotted-key snapshot subset the device consented to (bounded to
// wire.ReportFields at emit time, re-checked against server-side consent at
// ingest). Only the keys whose scope the device currently consents to are
// surfaced (VAL-SRV-012).
//
// Raw is the VERBATIM cr2 CentralReport bytes exactly as the agent sent them —
// the server persists them byte-faithfully and NEVER re-derives compliance or
// multipliers from them (RES-6, VAL-REPORT-001). Reconcile mirrors the report's
// embedded apply brief (nil on the report-only path). EffCurrent/EffDesired/
// DeltaRatio are lifted straight from the submitted report, never recomputed.
type Report struct {
	DevID       string    `json:"dev_id"`
	Rev         string    `json:"rev"`
	GeneratedAt time.Time `json:"generated_at"` // natural-key component (RES-11b)
	// Synthetic is the PERSISTED taint-at-write marker for fixture/dev-seam rows
	// (VAL-RCPT-008, D-002): a synthetic report is stamped by its WRITER (the store
	// Fixture, the dev-events seam) and the taint travels with the data through the
	// snapshot round trip. Readers that produce money/anomaly/trend figures must
	// exclude or disclose tainted rows — a boot flag is NOT a valid substitute
	// (store.Seed() runs unconditionally, so a restart would launder the rows).
	Synthetic  bool                   `json:"synthetic,omitempty"`
	EffCurrent float64                `json:"eff_current"`
	EffDesired float64                `json:"eff_desired"`
	DeltaRatio float64                `json:"delta_ratio"`
	Fields     map[string]any         `json:"fields"`
	Usage      []UsageRow             `json:"usage,omitempty"`      // per-model tokens (usage-scoped; cost derived server-side)
	Compliance []string               `json:"compliance,omitempty"` // observe-only codes, e.g. sensitive-work-on-personal-auth
	Raw        []byte                 `json:"-"`                    // verbatim cr2 report bytes (byte-faithful)
	Reconcile  *policy.ReconcileBrief `json:"reconcile,omitempty"`  // verbatim per-rec/violations
	ReceivedAt time.Time              `json:"received_at"`
}

// ---- Assignments & deploy history (§B assign/deploy a config) ----------------

// Cadence is how OFTEN a periodic deploy fires (VAL-DEPLOY-008). Every is a
// Go-duration string ("24h", "1h", "168h"); the server parses it and derives
// NextDeployAt. Empty Every ⇒ not a valid periodic cadence.
type Cadence struct {
	Every string `json:"every"`
}

// DeployWindow is the quiet-hours constraint on WHEN within the cadence a run
// may fire — distinct from cadence, which is how often (VAL-DEPLOY-010). It is
// policy only; the SPA never runs a timer against it.
type DeployWindow struct {
	Days  []string `json:"days"`  // lower-case weekday names: mon,tue,wed,thu,fri,sat,sun
	Start string   `json:"start"` // "HH:MM" local to TZ
	End   string   `json:"end"`   // "HH:MM" local to TZ
	TZ    string   `json:"tz"`    // IANA tz, e.g. "America/New_York"
}

// DeploySpec is the declarative deploy schedule carried by an Assignment
// (VAL-DEPLOY-008). Mode "manual" fires only on an explicit POST /v1/deploy;
// mode "periodic" is fired server-side on the cadence (the SPA runs no timer).
type DeploySpec struct {
	Mode    string  `json:"mode"` // "manual" | "periodic"
	Cadence Cadence `json:"cadence,omitempty"`
}

// Assignment binds an immutable config Rev to a deploy Target (one dev
// "dev:<id>" or the whole fleet "*") with a declarative DeploySpec + optional
// quiet-hours Window (§B assign a config to one/all devs). A fleet-wide ("*")
// assignment is created State="pending" behind a four-eyes ApprovalID and does
// not execute until a distinct approver co-signs (VAL-DEPLOY-003). NextDeployAt
// is the server-computed next periodic run time (nil for manual/pending).
type Assignment struct {
	ID           string        `json:"id"`
	Target       string        `json:"target"` // "dev:<id>" | "*"
	ConfigID     string        `json:"config_id"`
	Rev          string        `json:"rev"`
	Deploy       DeploySpec    `json:"deploy"`
	Window       *DeployWindow `json:"window,omitempty"`
	State        string        `json:"state"`                 // "active" | "pending"
	ApprovalID   string        `json:"approval_id,omitempty"` // set when State="pending" (target="*")
	NextDeployAt *time.Time    `json:"next_deploy_at,omitempty"`
	CreatedBy    string        `json:"created_by,omitempty"`
	CreatedAt    time.Time     `json:"created_at"`
}

// DeployRecord is one immutable deploy-history row (VAL-DEPLOY history +
// "audit entry per deploy"). Mode records whether the run was a manual push or a
// server-fired periodic run; Actor is the initiating admin (or "scheduler").
type DeployRecord struct {
	ID           string    `json:"id"`
	AssignmentID string    `json:"assignment_id"`
	Target       string    `json:"target"`
	ConfigID     string    `json:"config_id"`
	Rev          string    `json:"rev"`
	Mode         string    `json:"mode"` // "manual" | "periodic" | "rollout" | "rollback"
	Actor        string    `json:"actor"`
	At           time.Time `json:"at"`
	// Ring tags a per-ring row emitted by the staged-rollout engine
	// (pending→ring0→…→complete). Empty for a plain manual/periodic deploy; set
	// to the ring name for a Mode="rollout"/"rollback" progression row so the
	// deploy-history log reads ring-by-ring (revamp B3).
	Ring string `json:"ring,omitempty"`
}

// VersionBucket is one row of the pre-aggregated fleet version-drift histogram
// (VAL-SRV-011): the count of devices reporting a given agent/cli version pair.
type VersionBucket struct {
	AgentVer string `json:"agent_ver"`
	CLIVer   string `json:"cli_ver"`
	Count    int    `json:"count"`
}

// VersionHistogram is the server-pre-aggregated version inventory. Total is the
// fleet size; the bucket counts sum to Total. ETag is a content hash for the
// SPA's conditional GET (VAL-SRV-011).
type VersionHistogram struct {
	Buckets []VersionBucket `json:"buckets"`
	Total   int             `json:"total"`
	ETag    string          `json:"etag"`
}

// Store is the central persistence abstraction (DESIGN §5). Memory implements it
// in-process; a SQLite/Postgres backend is a drop-in behind the same interface.
// Methods take a context for cancellation/tracing parity with a real DB backend.
type Store interface {
	// Devices & inventory.
	Devs(ctx context.Context) ([]Dev, error)
	Dev(ctx context.Context, devID string) (Dev, error)
	Consents(ctx context.Context, devID string) ([]Consent, error)
	HasConsent(ctx context.Context, devID, scope string) (bool, error)
	// GrantConsent grants scope for a device (dev-initiated, idempotent). It clears
	// any prior revoked/purged markers so a re-grant starts a fresh collection
	// window. Grant is dev-only (the server refuses an admin grant-on-behalf at the
	// handler, CONSENT-007).
	GrantConsent(ctx context.Context, devID, scope string) error
	// RevokeConsent forces scope OFF and runs the two-phase purge synchronously:
	// it stops ingest immediately (subsequent ingest re-checks live consent), erases
	// that scope's previously-collected data, decrements skill-blob refcounts and
	// GCs orphaned blobs for skills.content, records a purge_completed_at PROOF on
	// the consent row, and writes an audit entry (CONSENT-004/005/006). actor is the
	// initiator recorded in the audit log. It returns the purge-completed proof time.
	RevokeConsent(ctx context.Context, devID, scope, actor string) (proof time.Time, err error)
	// SetDevHostname persists a device's hostname. Ingest calls it ONLY when the
	// device grants inventory consent; without inventory consent the hostname is
	// never written and the read substitutes dev_id (PRIV-002).
	SetDevHostname(ctx context.Context, devID, hostname string) error
	LatestReport(ctx context.Context, devID string) (Report, error)
	VersionHistogram(ctx context.Context) (VersionHistogram, error)

	// Skills.
	DevSkills(ctx context.Context, devID string) ([]SkillRef, error)
	SkillContent(ctx context.Context, sha256 string) ([]byte, error) // AES-GCM-decrypted plaintext

	// Configs & the singleton org default.
	Configs(ctx context.Context) ([]Config, error)
	Config(ctx context.Context, id string) (Config, error)
	// SaveConfig stores a policy as an immutable, content-addressed rev, deduping
	// on the content hash (identical policy → same rev id, created=false;
	// VAL-CONFIG-002). The hash is both the rev id and the owning config id.
	SaveConfig(ctx context.Context, name string, policyJSON []byte, createdBy string) (ConfigRev, bool, error)
	// DeleteConfig removes the content-addressed rev revID, ErrNotFound when
	// unknown (VAL-CONFIG-003). Safe because revs are content-addressed and
	// re-creatable by re-saving.
	DeleteConfig(ctx context.Context, revID string) error
	OrgDefault(ctx context.Context) (configID, rev string, ok bool, err error)
	// SetOrgDefault directly re-assigns the singleton org default to (configID,
	// rev) — the verified-rollback re-assignment of a prior immutable rev
	// (VAL-SIGN-004). ErrNotFound when the (config, rev) pair is unknown.
	SetOrgDefault(ctx context.Context, configID, rev string) error

	// Suggestions (spine owns the accept/reject write; RES-19).
	Suggestions(ctx context.Context) ([]Suggestion, error)
	Suggestion(ctx context.Context, id string) (Suggestion, error)
	AcceptSuggestion(ctx context.Context, id, actor string) (ConfigRev, error)
	RejectSuggestion(ctx context.Context, id, actor string) error

	// Assignments & deploy history (§B assign/deploy a config to one/all devs).
	// CreateAssignment stores an assignment; a fleet-wide ("*") one is stored
	// State="pending" with ApprovalID and does not execute until ActivateAssignment
	// (VAL-DEPLOY-003). ActivateAssignment flips a pending assignment to active
	// (called from the four-eyes co-sign, applyOpLocked/OpAssign).
	CreateAssignment(ctx context.Context, a Assignment) (Assignment, error)
	Assignments(ctx context.Context) ([]Assignment, error)
	Assignment(ctx context.Context, id string) (Assignment, error)
	DeleteAssignment(ctx context.Context, id string) error
	ActivateAssignment(ctx context.Context, id string) (Assignment, error)
	// SetAssignmentApproval binds a pending fleet-wide assignment to its four-eyes
	// approval id so the SPA can correlate the two (VAL-DEPLOY-003).
	SetAssignmentApproval(ctx context.Context, id, approvalID string) error
	// SetAssignmentNextDeploy records the server-computed next periodic run time.
	SetAssignmentNextDeploy(ctx context.Context, id string, at time.Time) error
	// RecordDeploy appends an immutable deploy-history row; DeployHistory returns
	// the log newest-first (VAL-DEPLOY history).
	RecordDeploy(ctx context.Context, d DeployRecord) (DeployRecord, error)
	DeployHistory(ctx context.Context) ([]DeployRecord, error)

	// Four-eyes approval queue.
	CreateApproval(ctx context.Context, a Approval) (Approval, error)
	PendingApprovals(ctx context.Context) ([]Approval, error)
	Approval(ctx context.Context, id string) (Approval, error)
	ResolveApproval(ctx context.Context, id, approver, action string) (Approval, error)

	// Releases (signed pointer only; self-update apply is an adjacent seam).
	Release(ctx context.Context, version string) (Release, error)
	// PutRelease stores a ROOT-signed release pointer row (the offline sign
	// ceremony produced the Sig; the store never signs). Version/SHA256/Sig are
	// required. It is upsert-by-Version and persisted in the durable snapshot.
	PutRelease(ctx context.Context, r Release) error

	// ---- Audit log (hash-chained, append-only; DESIGN §17, P17) ------------

	// AppendAudit appends one hash-chained audit record for a privileged action
	// and returns the sealed entry. entry_hash = H(prev_hash ‖ entry); the append
	// is a single in-memory hash off the hot read path (<5ms). detail carries
	// non-secret structured context only (VAL-AUDIT-001/002).
	AppendAudit(ctx context.Context, actor, role, action, target string, detail map[string]string) (audit.Entry, error)
	// AuditEntries returns the full audit chain in append order — the auditor-
	// facing read + the chain-verification source (VAL-AUDIT-001).
	AuditEntries(ctx context.Context) ([]audit.Entry, error)
	// VerifyAuditChain reports whether the chain is intact; on a tamper it returns
	// the index of the first broken entry (ok=false), else brokenAt=-1/ok=true.
	VerifyAuditChain(ctx context.Context) (brokenAt int, ok bool, err error)

	// PurgeExpired evicts reports whose GeneratedAt is older than the retention
	// window and returns the count evicted. retention ≤ 0 keeps the historic
	// default (MaxAge, 90d) so existing callers/tests are unchanged; a positive
	// retention is the configurable org-settings window (VAL-ORG-005A) the server
	// retention sweeper passes. The audit chain is intentionally NOT purged (the
	// documented P10 exception, SEAM-AUDIT-ARCHIVE) (VAL-AUDIT-006).
	PurgeExpired(ctx context.Context, now time.Time, retention time.Duration) (purged int, err error)

	// ---- Enrollment & device identity (RES-15) -----------------------------

	// CreateDev inserts a device row keyed by the server-generated opaque dev_id
	// (dev.DevID must be set by the caller from NewDevID — never client input).
	// EnrolledAt/LastSeen default to now when zero. Returns the stored row.
	CreateDev(ctx context.Context, dev Dev) (Dev, error)

	// CreateEnrollToken stores a single-use enrollment token by its HASH only —
	// no plaintext is ever persisted (VAL-ENROLL-002). expiresAt must be ≤24h out;
	// the caller enforces the ceiling. Returns the stored (plaintext-free) row.
	CreateEnrollToken(ctx context.Context, name, tokenHash string, expiresAt time.Time, createdBy string) (EnrollToken, error)
	// EnrollTokens lists outstanding tokens (never a plaintext value — the type
	// carries none). Revoked+used rows are included with their state flags.
	EnrollTokens(ctx context.Context) ([]EnrollToken, error)
	// RevokeEnrollToken marks an unused token revoked so it can no longer enroll.
	RevokeEnrollToken(ctx context.Context, id string) error
	// ConsumeEnrollToken verifies a token by its hash and BURNS it (single use):
	// it sets used_at and returns the row, or ErrNotFound / ErrTokenExpired /
	// ErrTokenUsed / ErrTokenRevoked. A second consume of the same token fails.
	ConsumeEnrollToken(ctx context.Context, tokenHash string, now time.Time) (EnrollToken, error)

	// PutCert records an issued device cert by serial so it can feed the denylist
	// and map a presented renew cert back to its dev_id.
	PutCert(ctx context.Context, cert DeviceCert) error
	// Cert reads a recorded device cert by serial.
	Cert(ctx context.Context, serial string) (DeviceCert, error)
	// DenylistCert marks a serial revoked (revoked devices cannot self-renew).
	DenylistCert(ctx context.Context, serial string) error
	// IsCertDenylisted reports whether a serial is on the revocation denylist.
	IsCertDenylisted(ctx context.Context, serial string) (bool, error)
	// DevCertSerials lists every cert serial ever issued to devID, sorted — the
	// offboarding revoke denylists them all (VAL-FRIEND-015).
	DevCertSerials(ctx context.Context, devID string) ([]string, error)
	// SetDevStatus updates a device's lifecycle status (offboarding marks
	// "revoked"). ErrNotFound for an unknown dev.
	SetDevStatus(ctx context.Context, devID, status string) error

	// TouchDev bumps a device's LastSeen to now — the fleet heartbeat (B6). The
	// agent-plane auth chokepoint (requireAgent) calls it on every mTLS device
	// request so last_seen reflects real activity instead of freezing at enroll.
	// An activity timestamp is not consent-gated PII. An unknown dev is a no-op
	// (nil), never an error on the request path.
	TouchDev(ctx context.Context, devID string) error

	// DesiredVersion returns the server-authoritative DesiredState Version for a
	// device (the anti-replay version_floor handed out at enroll/renew). Unknown
	// devices report 0.
	DesiredVersion(ctx context.Context, devID string) (uint64, error)
	// SetDesiredVersion advances a device's authoritative DesiredState Version.
	SetDesiredVersion(ctx context.Context, devID string, v uint64) error

	// Desired-state distribution (RES-7): the SIGNED per-dev DesiredState the agent
	// pulls (with a content ETag for the 304 fast path), and the current root-signed
	// TrustBundle served as the offline sub-key-rotation fallback (VAL-DESIRED-001/008).
	// Signing is the online sub-key seam (internal/sign) — the store only holds and
	// serves the already-signed units. Both return ErrNotFound when none is deployed.
	Desired(ctx context.Context, devID string) (desired wire.DesiredState, etag string, err error)
	Trust(ctx context.Context) (bundle wire.TrustBundle, etag string, err error)
	// SetDesired caches devID's already-SIGNED DesiredState (re)computing its ETag.
	// The verified-rollback path uses it to re-issue a device's re-signed unit
	// (VAL-SIGN-004); the store never signs (signing is the online sub-key seam).
	SetDesired(devID string, d wire.DesiredState) error

	// ---- Report ingest (POST /v1/report) -----------------------------------

	// UpsertReport persists a central report VERBATIM keyed on the natural key
	// (DevID, GeneratedAt) (RES-11b). A re-send of the same (dev_id, generated_at)
	// updates-or-noops the single row rather than creating a duplicate; created is
	// true only when the row did not previously exist. ReceivedAt defaults to now
	// when zero. No server-side re-derivation occurs (RES-6).
	UpsertReport(ctx context.Context, rep Report) (created bool, err error)
	// DevReports returns every retained report row for a device, ordered by
	// ascending GeneratedAt. It backs the (dev_id, generated_at) idempotency proof
	// (exactly one row per natural key).
	DevReports(ctx context.Context, devID string) ([]Report, error)

	// ---- Friend substrate (RES-FRIEND) --------------------------------------

	// ApplyFriendAction runs the pure friend Transition table (the spine-local
	// mirror of social's — mirrors-not-imports) for the mTLS-authenticated actor
	// against peer, atomically deriving the actor-relative current state and
	// persisting the result: friends(a,b,state∈{pending,accepted}) plus the
	// directed blocks(blocker,blocked) relation on block/unblock. Spine is the
	// SOLE applier — the agent-local mirror is never authority (VAL-FRIEND-005).
	// An illegal action returns an error wrapping ErrFriendIllegal with no
	// partial write (VAL-FRIEND-006); Applied=false with nil error means
	// accepted-but-silently-dropped (target had blocked the actor — block
	// privacy, respond as if applied).
	ApplyFriendAction(ctx context.Context, actor, peer string, action FriendAction) (FriendApply, error)
	// FriendEdge is the authoritative edge read for a pair (order-insensitive);
	// ErrNotFound when no edge exists. The /v1 read route rides this.
	FriendEdge(ctx context.Context, a, b string) (FriendEdge, error)
	// IsBlocked reports whether the directed blocks(blocker,blocked) row exists
	// (the ingress block-drop check rides this).
	IsBlocked(ctx context.Context, blocker, blocked string) (bool, error)
	// FriendEdgesFor returns devID's authoritative relation set — the friends
	// edges incident to devID plus devID's OWN outgoing blocks rows, never a
	// block against devID (no blocked_in, ADR-T5-4) — sorted by PeerID. It backs
	// the GET /v1/friends read route (VAL-FRIEND-010/014).
	FriendEdgesFor(ctx context.Context, devID string) ([]FriendPeerEdge, error)
	// PurgeDevRelations removes every friend edge incident to devID and every
	// blocks row where devID is blocker or blocked — the central offboarding
	// purge (VAL-FRIEND-015/016). Idempotent; returns the purge counts.
	PurgeDevRelations(ctx context.Context, devID string) (edges, blocks int, err error)

	// ---- Skill blob CAS (PUT /v1/skills/{sha256}) --------------------------

	// HasBlob reports whether the content-addressed skill blob is already stored,
	// so the report response can list only the shas the server LACKS and the
	// upload path can dedupe without re-encrypting (CAS dedupe, VAL-REPORT-005/006).
	HasBlob(ctx context.Context, sha256 string) (bool, error)
	// PutSkillBlob AES-GCM-encrypts and refcounts a skill blob into the CAS keyed
	// by its content sha256. created is true on a new blob (encrypt+store) and
	// false when the sha already existed (refcount bump only, NO re-encrypt —
	// never pay/transfer twice, VAL-REPORT-006).
	PutSkillBlob(ctx context.Context, sha256 string, plaintext []byte) (created bool, err error)
	// RefSkillBlob records that a device references a CAS blob so the refcount
	// reflects distinct referencing devices. The upload path calls it after
	// PutSkillBlob so a later skills.content purge decrements and GCs correctly
	// (CONSENT-006). Idempotent per (dev, sha).
	RefSkillBlob(ctx context.Context, devID, sha256 string) error

	// ---- Mission-003 fleet-plane entities (W-FOUND scaffolding) --------------
	// Types + Memory impls live in the per-feature store files (teams.go,
	// segments.go, plans.go, notifications.go, orgsettings.go, receipts.go,
	// rollout_state.go); persistence rides persistedState (persist.go). No SQL
	// migration: the SQLite backend persists the same JSON snapshot in one row.

	// Teams as real entities (VAL-TEAM-001/002/003/008). SetDevTeam is THE
	// missing Dev.TeamID writer; teamID "" unassigns. DeleteTeam honestly
	// unassigns its member devices (never leaves a dangling team_id).
	CreateTeam(ctx context.Context, name, createdBy string) (Team, error)
	Teams(ctx context.Context) ([]Team, error)
	Team(ctx context.Context, id string) (Team, error)
	RenameTeam(ctx context.Context, id, name string) (Team, error)
	DeleteTeam(ctx context.Context, id string) error
	SetDevTeam(ctx context.Context, devID, teamID string) error
	// SetEnrollTokenTeam binds an enroll token to a team so a device consuming it
	// lands in that team at enroll (VAL-TEAM-006); "" clears it, a nonexistent
	// team or token is ErrNotFound.
	SetEnrollTokenTeam(ctx context.Context, tokenID, teamID string) error

	// Device tags + dynamic segments (VAL-SEG-001/003/004). SetDevTags REPLACES
	// the tag set. Segment predicates are the CLOSED SegmentMatch grammar,
	// validated at write time by the handler lane.
	SetDevTags(ctx context.Context, devID string, tags []string) error
	CreateSegment(ctx context.Context, seg Segment) (Segment, error)
	Segments(ctx context.Context) ([]Segment, error)
	Segment(ctx context.Context, id string) (Segment, error)
	UpdateSegment(ctx context.Context, seg Segment) (Segment, error)
	DeleteSegment(ctx context.Context, id string) error

	// Per-admin Levers plans (VAL-PLAN-001/003/004). All reads are OWNER-SCOPED:
	// another admin's plan id yields ErrNotFound (no existence leak).
	CreatePlan(ctx context.Context, p Plan) (Plan, error)
	Plans(ctx context.Context, ownerSub string) ([]Plan, error)
	Plan(ctx context.Context, ownerSub, id string) (Plan, error)
	UpdatePlan(ctx context.Context, p Plan) (Plan, error)
	DeletePlan(ctx context.Context, ownerSub, id string) error

	// Per-admin notification feed + read-state (VAL-NOTIF-001/002/007). Fan-out
	// model: PER-ADMIN ROWS (n.Sub is the recipient), so the retention bound is
	// per admin and cross-admin enumeration is structurally impossible. Add
	// dedupes on (Sub, DedupeKey) and evicts oldest past MaxNotificationsPerAdmin.
	AddNotification(ctx context.Context, n Notification) (Notification, error)
	Notifications(ctx context.Context, sub string) ([]Notification, error)
	MarkNotificationRead(ctx context.Context, sub, id string) error
	MarkAllNotificationsRead(ctx context.Context, sub string) (marked int, err error)

	// Org settings singleton (VAL-ORG-001..006). OrgSettings returns
	// DefaultOrgSettings() when unset — documented defaults, never an empty
	// object. The type carries NO SSO secret field (FORK-7) and NO audit_days
	// (FORK-6) by design.
	OrgSettings(ctx context.Context) (OrgSettings, error)
	SetOrgSettings(ctx context.Context, s OrgSettings) error

	// Issued savings receipts + their audit-chain anchor (VAL-RCPT-006, FORK-3).
	PutReceipt(ctx context.Context, r Receipt) (Receipt, error)
	Receipt(ctx context.Context, id string) (Receipt, error)
	Receipts(ctx context.Context) ([]Receipt, error)

	// Rollout-state persistence (VAL-ROLL-007): the server's live ring/wave state
	// (today RAM-only, server.go rolloutsByID) snapshotted as OPAQUE JSON blobs
	// keyed by rollout id, so a restart restores in-flight rollouts. The blob
	// shape is the server's RolloutStatus — the store never interprets it.
	PutRolloutState(ctx context.Context, id string, state []byte) error
	RolloutStates(ctx context.Context) (map[string][]byte, error)
	DeleteRolloutState(ctx context.Context, id string) error
}
