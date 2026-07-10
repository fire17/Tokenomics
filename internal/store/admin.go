package store

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

// Admin identity + audit + break-glass persistence (SEAM-STORE, VAL-SEAM-STORE-001).
//
// This file is the AdminStore relocated from internal/server (revamp-A1 verdict B:
// "AdminStore mislayered in internal/server → internal/store"). internal/server
// keeps type aliases + constructor relays so its auth/handler code is unchanged;
// the storage concern — rows, durability, the SQL backend in sqlstore.go — lives
// here with the rest of the control-plane persistence.

// Role is an RBAC role — a named capability bundle (DESIGN §7). v1 ships the six
// fixed roles; custom roles / fine-grained caps are the SEAM-RBAC deferral. The
// role→capability policy map stays in internal/server (an authz concern); the
// store only knows the enum so it can validate writes.
type Role string

// The six fixed RBAC roles v1 ships (DESIGN §7).
const (
	RoleOwner     Role = "Owner"
	RoleAdmin     Role = "Admin"
	RoleTeamAdmin Role = "TeamAdmin"
	RoleApprover  Role = "Approver"
	RoleAuditor   Role = "Auditor"
	RoleViewer    Role = "Viewer"
)

// validRoles is the storage-level enum gate for SetAdminRole. It mirrors the six
// roles internal/server maps to capabilities; an unknown role is a caller bug and
// is refused rather than persisted.
var validRoles = map[Role]bool{
	RoleOwner: true, RoleAdmin: true, RoleTeamAdmin: true,
	RoleApprover: true, RoleAuditor: true, RoleViewer: true,
}

// Admin is an authenticated org principal's persisted identity row (the `admins`
// table). Role is the SINGLE server-authoritative source of a principal's
// privilege — the OIDC session carries only the identity (sub/email); the role is
// looked up here on every request, so a client can never assert its own role
// (§7, ADR-S15). A newly-provisioned admin defaults to the least-privilege
// `viewer` role (VAL-RBAC-002); privilege is granted explicitly by elevation.
type Admin struct {
	Sub       string    `json:"sub"`   // stable OIDC subject (four-eyes distinctness key)
	Email     string    `json:"email"` // may be empty
	Role      Role      `json:"role"`
	Teams     []string  `json:"teams,omitempty"` // delegated team scope (GAP-005); "*" ⇒ fleet
	CreatedAt time.Time `json:"created_at"`
}

// AuditRecord is a first-class, append-only audit row. Every privileged action
// (mutation, login, break-glass, bootstrap, freeze) emits one, and it ALWAYS
// records the acting principal's Role (VAL-RBAC-001 evidence: "audit records role
// on each privileged action"). Alert marks a record that must additionally page
// an operator (break-glass use, §7 / ADR-S31). It NEVER carries a secret value.
type AuditRecord struct {
	ID     string    `json:"id"`
	At     time.Time `json:"at"`
	Action string    `json:"action"` // e.g. "POST /v1/freeze", "auth.login", "auth.break_glass"
	Sub    string    `json:"sub"`
	Role   Role      `json:"role"`
	Target string    `json:"target,omitempty"`
	Detail string    `json:"detail,omitempty"`
	Alert  bool      `json:"alert,omitempty"`
}

// ErrBootstrapClosed is returned by BootstrapOwner when an admin already exists —
// the first-owner window is single-shot (VAL-RBAC-007).
var ErrBootstrapClosed = errors.New("admin store: bootstrap window closed (an admin already exists)")

// ErrBreakGlassSpent is returned when a break-glass credential has already been
// used (single-use, VAL-RBAC-006).
var ErrBreakGlassSpent = errors.New("admin store: break-glass credential already used")

// AdminStore persists org principals, the append-only audit log, and the
// single-use break-glass credential. It is deliberately a SEPARATE interface from
// the fleet Store (auth identity vs fleet data), but both now live in this
// package: the in-memory impl backs tests and single-run servers, the file-backed
// impl gives the CLI bootstrap two-invocation persistence, and the SQLite impl
// (sqlstore.go) is the durable SEAM-STORE backend a server restart survives on.
type AdminStore interface {
	// UpsertAdmin returns the admin for sub, creating it at role=viewer if absent
	// (least-privilege default, VAL-RBAC-002). created reports whether a new row
	// was written. It is the identity sink the OIDC callback calls on every login.
	UpsertAdmin(ctx context.Context, sub, email string) (a Admin, created bool, err error)
	// Admin returns the admin row for sub, or ErrNotFound.
	Admin(ctx context.Context, sub string) (Admin, error)
	// SetAdminRole elevates/demotes an admin (explicit privilege grant).
	SetAdminRole(ctx context.Context, sub string, role Role) error
	// SetAdminTeams sets the delegated team scope an admin is bound to (GAP-005).
	// A team-scoped role (TeamAdmin/Approver) may act only on targets within these
	// teams; the wildcard "*" grants fleet scope. Owner/Admin ignore it (fleet).
	SetAdminTeams(ctx context.Context, sub string, teams []string) error
	// Admins lists all admin rows (sorted by sub) for the audit/admin surfaces.
	Admins(ctx context.Context) ([]Admin, error)
	// CountAdmins reports how many admin rows exist (bootstrap window gate).
	CountAdmins(ctx context.Context) (int, error)
	// BootstrapOwner writes a single owner keyed by sub, REFUSING with
	// ErrBootstrapClosed if any admin already exists (VAL-RBAC-007).
	BootstrapOwner(ctx context.Context, sub, email string) (Admin, error)

	// AppendAudit appends an audit record (id/at filled when zero) and returns it.
	AppendAudit(ctx context.Context, rec AuditRecord) (AuditRecord, error)
	// AuditLog returns the append-only audit log in chronological order.
	AuditLog(ctx context.Context) ([]AuditRecord, error)

	// SetBreakGlass installs the argon2id hash of the emergency credential,
	// resetting its single-use state. Passing an empty hash disables break-glass.
	SetBreakGlass(ctx context.Context, argon2idHash string) error
	// ConsumeBreakGlass verifies the presented credential against the installed
	// argon2id hash and BURNS it (single-use). It returns ErrNotFound when no
	// credential is installed, ErrBreakGlassSpent on a second use, or a bad-match
	// error. A successful consume can happen at most once per SetBreakGlass.
	ConsumeBreakGlass(ctx context.Context, presented string) error
}

// ---- argon2id credential hashing (break-glass, VAL-RBAC-006) ----------------

const (
	agTime    = 1
	agMemory  = 64 * 1024 // 64 MiB
	agThreads = 4
	agKeyLen  = 32
	agSaltLen = 16
)

// HashBreakGlass returns a PHC-style argon2id encoding of cred. The salt is
// random per call, so two hashes of the same credential differ — the stored form
// never reveals the credential and is safe to place in a config file.
func HashBreakGlass(cred string) (string, error) {
	salt := make([]byte, agSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(cred), salt, agTime, agMemory, agThreads, agKeyLen)
	return fmt.Sprintf(
		"argon2id$%d$%d$%d$%s$%s",
		agTime, agMemory, agThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// verifyBreakGlass reports whether presented matches the argon2id-encoded hash in
// constant time. A malformed encoding never matches.
func verifyBreakGlass(encoded, presented string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "argon2id" {
		return false
	}
	var t, mem, th int
	if _, err := fmt.Sscanf(parts[1]+" "+parts[2]+" "+parts[3], "%d %d %d", &t, &mem, &th); err != nil {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(presented), salt, uint32(t), uint32(mem), uint8(th), uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// NewAuditID returns a random audit-record id.
func NewAuditID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "aud-" + hex.EncodeToString(b[:])
}

// ---- in-memory AdminStore ---------------------------------------------------

// memAdminStore is the in-process AdminStore backing tests and single-run
// servers. It is safe for concurrent use.
type memAdminStore struct {
	mu    sync.Mutex
	now   func() time.Time
	data  adminData
	audit []AuditRecord
}

// adminData is the serializable core shared with the file-backed impl.
type adminData struct {
	Admins        map[string]Admin `json:"admins"`
	BreakGlass    string           `json:"break_glass_hash,omitempty"`
	BreakGlassUse bool             `json:"break_glass_used,omitempty"`
}

// NewMemAdminStore returns an empty in-memory AdminStore.
func NewMemAdminStore() AdminStore {
	return &memAdminStore{now: time.Now, data: adminData{Admins: map[string]Admin{}}}
}

func (s *memAdminStore) UpsertAdmin(_ context.Context, sub, email string) (Admin, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a, ok := s.data.Admins[sub]; ok {
		if email != "" && a.Email != email {
			a.Email = email
			s.data.Admins[sub] = a
		}
		return a, false, nil
	}
	a := Admin{Sub: sub, Email: email, Role: RoleViewer, CreatedAt: s.now()}
	s.data.Admins[sub] = a
	return a, true, nil
}

func (s *memAdminStore) Admin(_ context.Context, sub string) (Admin, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.data.Admins[sub]
	if !ok {
		return Admin{}, ErrNotFound
	}
	return a, nil
}

func (s *memAdminStore) SetAdminRole(_ context.Context, sub string, role Role) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.data.Admins[sub]
	if !ok {
		return ErrNotFound
	}
	if !validRoles[role] {
		return fmt.Errorf("admin store: unknown role %q", role)
	}
	a.Role = role
	s.data.Admins[sub] = a
	return nil
}

func (s *memAdminStore) SetAdminTeams(_ context.Context, sub string, teams []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.data.Admins[sub]
	if !ok {
		return ErrNotFound
	}
	a.Teams = teams
	s.data.Admins[sub] = a
	return nil
}

func (s *memAdminStore) Admins(_ context.Context) ([]Admin, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sortedAdmins(s.data.Admins), nil
}

func (s *memAdminStore) CountAdmins(_ context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.data.Admins), nil
}

func (s *memAdminStore) BootstrapOwner(_ context.Context, sub, email string) (Admin, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data.Admins) > 0 {
		return Admin{}, ErrBootstrapClosed
	}
	a := Admin{Sub: sub, Email: email, Role: RoleOwner, CreatedAt: s.now()}
	s.data.Admins[sub] = a
	return a, nil
}

func (s *memAdminStore) AppendAudit(_ context.Context, rec AuditRecord) (AuditRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec.ID == "" {
		rec.ID = NewAuditID()
	}
	if rec.At.IsZero() {
		rec.At = s.now()
	}
	s.audit = append(s.audit, rec)
	return rec, nil
}

func (s *memAdminStore) AuditLog(_ context.Context) ([]AuditRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AuditRecord, len(s.audit))
	copy(out, s.audit)
	return out, nil
}

func (s *memAdminStore) SetBreakGlass(_ context.Context, hash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.BreakGlass = hash
	s.data.BreakGlassUse = false
	return nil
}

func (s *memAdminStore) ConsumeBreakGlass(_ context.Context, presented string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.BreakGlass == "" {
		return ErrNotFound
	}
	if s.data.BreakGlassUse {
		return ErrBreakGlassSpent
	}
	if !verifyBreakGlass(s.data.BreakGlass, presented) {
		return errors.New("admin store: break-glass credential mismatch")
	}
	s.data.BreakGlassUse = true // burn on success (single-use)
	return nil
}

// ---- file-backed AdminStore (CLI bootstrap persistence) ---------------------

// fileAdminStore persists adminData to a JSON file so the CLI bootstrap and a
// running server share state across process invocations (VAL-RBAC-007's
// two-invocation transcript). The audit log stays in-process (not needed for the
// bootstrap proof); the SQLite backend (sqlstore.go) persists both. Every
// mutation load-modify-saves under a process mutex; cross-process bootstrap is
// sequential so no lock file is needed for v1.
type fileAdminStore struct {
	memAdminStore
	path string
}

// NewFileAdminStore opens (or lazily creates) a JSON-file-backed AdminStore.
func NewFileAdminStore(path string) (AdminStore, error) {
	s := &fileAdminStore{path: path}
	s.now = time.Now
	s.data = adminData{Admins: map[string]Admin{}}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *fileAdminStore) load() error {
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(b) == 0 {
		return nil
	}
	var d adminData
	if err := json.Unmarshal(b, &d); err != nil {
		return err
	}
	if d.Admins == nil {
		d.Admins = map[string]Admin{}
	}
	s.data = d
	return nil
}

func (s *fileAdminStore) save() error {
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *fileAdminStore) UpsertAdmin(ctx context.Context, sub, email string) (Admin, bool, error) {
	a, created, err := s.memAdminStore.UpsertAdmin(ctx, sub, email)
	if err == nil && created {
		err = s.persist()
	}
	return a, created, err
}

func (s *fileAdminStore) SetAdminRole(ctx context.Context, sub string, role Role) error {
	if err := s.memAdminStore.SetAdminRole(ctx, sub, role); err != nil {
		return err
	}
	return s.persist()
}

func (s *fileAdminStore) SetAdminTeams(ctx context.Context, sub string, teams []string) error {
	if err := s.memAdminStore.SetAdminTeams(ctx, sub, teams); err != nil {
		return err
	}
	return s.persist()
}

func (s *fileAdminStore) BootstrapOwner(ctx context.Context, sub, email string) (Admin, error) {
	a, err := s.memAdminStore.BootstrapOwner(ctx, sub, email)
	if err != nil {
		return a, err
	}
	return a, s.persist()
}

func (s *fileAdminStore) SetBreakGlass(ctx context.Context, hash string) error {
	if err := s.memAdminStore.SetBreakGlass(ctx, hash); err != nil {
		return err
	}
	return s.persist()
}

func (s *fileAdminStore) ConsumeBreakGlass(ctx context.Context, presented string) error {
	if err := s.memAdminStore.ConsumeBreakGlass(ctx, presented); err != nil {
		return err
	}
	return s.persist()
}

// persist snapshots data under the lock and writes it out.
func (s *fileAdminStore) persist() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.save()
}

func sortedAdmins(m map[string]Admin) []Admin {
	out := make([]Admin, 0, len(m))
	for _, a := range m {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Sub < out[j].Sub })
	return out
}
