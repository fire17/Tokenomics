package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver (no cgo; static binary)

	"tokenomics/internal/core/safeio"
)

// SQLite SEAM-STORE backend (VAL-SEAM-STORE-001; dossier revamp-A1-server-plane.md
// gap 9 "persistence RAM-only … SEAM-STORE unbuilt" + verdicts A/B).
//
// One .db file durably holds BOTH planes so a server process restart loses
// nothing:
//   - admin identity/audit/break-glass in real relational tables (SQLAdminStore),
//   - the fleet-store state as the versioned single-row snapshot the Memory
//     flusher (persist.go) already produces — same persistedState JSON, stored
//     transactionally instead of temp-file+rename. Per-entity normalization of
//     the fleet plane is the Postgres >5k-device seam behind the same Store
//     interface, deliberately not duplicated here.
//
// Path selection is by extension (IsSQLitePath): pointing --admin-db / --store-db
// at *.db/*.sqlite/*.sqlite3 picks this backend; any other path keeps the
// original JSON files byte-compatible (no migration forced on existing deploys).

// IsSQLitePath reports whether path selects the SQLite SEAM-STORE backend.
func IsSQLitePath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".db", ".sqlite", ".sqlite3":
		return true
	}
	return false
}

// openStoreDB opens (creating if absent) the SEAM-STORE database at path,
// mirroring OpenMessageDB's hardening: file created 0600 before the driver
// touches it, WAL + busy_timeout pragmas, a single connection to keep writes
// serial, and 0600 re-asserted on the WAL sidecars (VAL-SEC-009).
func openStoreDB(path string) (*sql.DB, error) {
	mem := path == ":memory:" || strings.HasPrefix(path, "file::memory:")
	if !mem {
		if err := safeio.CreatePrivate(path); err != nil {
			return nil, err
		}
	}
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := initStoreSchema(db); err != nil {
		db.Close()
		return nil, err
	}
	if !mem {
		for _, p := range []string{path, path + "-wal", path + "-shm"} {
			if err := safeio.ChmodPrivate(p); err != nil {
				db.Close()
				return nil, fmt.Errorf("store: harden seam-store db permissions (%s): %w", p, err)
			}
		}
	}
	return db, nil
}

func initStoreSchema(db *sql.DB) error {
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS admins (
  sub        TEXT PRIMARY KEY,
  email      TEXT NOT NULL DEFAULT '',
  role       TEXT NOT NULL,
  teams      TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS admin_audit (
  seq    INTEGER PRIMARY KEY AUTOINCREMENT,
  id     TEXT NOT NULL,
  at     TEXT NOT NULL,
  action TEXT NOT NULL,
  sub    TEXT NOT NULL DEFAULT '',
  role   TEXT NOT NULL DEFAULT '',
  target TEXT NOT NULL DEFAULT '',
  detail TEXT NOT NULL DEFAULT '',
  alert  INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS admin_breakglass (
  id   INTEGER PRIMARY KEY CHECK (id = 1),
  hash TEXT NOT NULL DEFAULT '',
  used INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS fleet_snapshot (
  id         INTEGER PRIMARY KEY CHECK (id = 1),
  state      BLOB NOT NULL,
  updated_at TEXT NOT NULL
);`)
	return err
}

// ---- SQLite AdminStore -------------------------------------------------------

// SQLAdminStore is the SQLite-backed AdminStore: admins, the append-only audit
// log, and the single-use break-glass credential all survive a process restart.
// A single open connection serializes statements; the mutex serializes the
// check-then-write sequences (upsert-create, bootstrap window, break-glass burn)
// so they stay atomic without SQL-dialect upsert tricks (v1 single-process; the
// Postgres seam swaps these for ON CONFLICT/transactions).
type SQLAdminStore struct {
	mu  sync.Mutex
	db  *sql.DB
	now func() time.Time
}

// NewSQLAdminStore opens (creating if absent) the SQLite-backed AdminStore at
// path. The same path may simultaneously host the fleet snapshot (persist.go
// routes there when IsSQLitePath) — one durable SEAM-STORE file.
func NewSQLAdminStore(path string) (*SQLAdminStore, error) {
	db, err := openStoreDB(path)
	if err != nil {
		return nil, err
	}
	return &SQLAdminStore{db: db, now: time.Now}, nil
}

// Close releases the database handle.
func (s *SQLAdminStore) Close() error { return s.db.Close() }

// SetNow pins the store clock (tests).
func (s *SQLAdminStore) SetNow(now func() time.Time) { s.now = now }

const adminCols = "sub, email, role, teams, created_at"

func scanAdmin(row interface{ Scan(...any) error }) (Admin, error) {
	var a Admin
	var teams, created string
	if err := row.Scan(&a.Sub, &a.Email, (*string)(&a.Role), &teams, &created); err != nil {
		return Admin{}, err
	}
	if teams != "" {
		if err := json.Unmarshal([]byte(teams), &a.Teams); err != nil {
			return Admin{}, fmt.Errorf("admin store: corrupt teams for %s: %w", a.Sub, err)
		}
	}
	t, err := time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return Admin{}, fmt.Errorf("admin store: corrupt created_at for %s: %w", a.Sub, err)
	}
	a.CreatedAt = t
	return a, nil
}

func encodeTeams(teams []string) (string, error) {
	if len(teams) == 0 {
		return "", nil
	}
	b, err := json.Marshal(teams)
	return string(b), err
}

// UpsertAdmin returns (creating at least-privilege viewer if absent) the admin
// row for sub, refreshing a changed email (VAL-RBAC-002).
func (s *SQLAdminStore) UpsertAdmin(ctx context.Context, sub, email string) (Admin, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.admin(ctx, sub)
	switch {
	case err == nil:
		if email != "" && a.Email != email {
			if _, err := s.db.ExecContext(ctx, `UPDATE admins SET email = ? WHERE sub = ?`, email, sub); err != nil {
				return Admin{}, false, err
			}
			a.Email = email
		}
		return a, false, nil
	case errors.Is(err, ErrNotFound):
		a = Admin{Sub: sub, Email: email, Role: RoleViewer, CreatedAt: s.now().UTC()}
		if err := s.insertAdmin(ctx, a); err != nil {
			return Admin{}, false, err
		}
		return a, true, nil
	default:
		return Admin{}, false, err
	}
}

func (s *SQLAdminStore) insertAdmin(ctx context.Context, a Admin) error {
	teams, err := encodeTeams(a.Teams)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO admins (`+adminCols+`) VALUES (?, ?, ?, ?, ?)`,
		a.Sub, a.Email, string(a.Role), teams, a.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

// admin is the lock-free read shared by the mutating check-then-write paths.
func (s *SQLAdminStore) admin(ctx context.Context, sub string) (Admin, error) {
	a, err := scanAdmin(s.db.QueryRowContext(ctx,
		`SELECT `+adminCols+` FROM admins WHERE sub = ?`, sub))
	if errors.Is(err, sql.ErrNoRows) {
		return Admin{}, ErrNotFound
	}
	return a, err
}

// Admin returns the admin row for sub, or ErrNotFound.
func (s *SQLAdminStore) Admin(ctx context.Context, sub string) (Admin, error) {
	return s.admin(ctx, sub)
}

// SetAdminRole elevates/demotes an admin; unknown roles are refused, missing
// subs return ErrNotFound.
func (s *SQLAdminStore) SetAdminRole(ctx context.Context, sub string, role Role) error {
	if !validRoles[role] {
		return fmt.Errorf("admin store: unknown role %q", role)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE admins SET role = ? WHERE sub = ?`, string(role), sub)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetAdminTeams sets the delegated team scope for sub (GAP-005).
func (s *SQLAdminStore) SetAdminTeams(ctx context.Context, sub string, teams []string) error {
	enc, err := encodeTeams(teams)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE admins SET teams = ? WHERE sub = ?`, enc, sub)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Admins lists all admin rows sorted by sub.
func (s *SQLAdminStore) Admins(ctx context.Context) ([]Admin, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+adminCols+` FROM admins ORDER BY sub`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Admin
	for rows.Next() {
		a, err := scanAdmin(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// CountAdmins reports how many admin rows exist (bootstrap window gate).
func (s *SQLAdminStore) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM admins`).Scan(&n)
	return n, err
}

// BootstrapOwner writes the single first owner, refusing with
// ErrBootstrapClosed once any admin exists (VAL-RBAC-007).
func (s *SQLAdminStore) BootstrapOwner(ctx context.Context, sub, email string) (Admin, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.CountAdmins(ctx)
	if err != nil {
		return Admin{}, err
	}
	if n > 0 {
		return Admin{}, ErrBootstrapClosed
	}
	a := Admin{Sub: sub, Email: email, Role: RoleOwner, CreatedAt: s.now().UTC()}
	if err := s.insertAdmin(ctx, a); err != nil {
		return Admin{}, err
	}
	return a, nil
}

// AppendAudit appends an audit row (id/at filled when zero) and returns it.
func (s *SQLAdminStore) AppendAudit(ctx context.Context, rec AuditRecord) (AuditRecord, error) {
	if rec.ID == "" {
		rec.ID = NewAuditID()
	}
	if rec.At.IsZero() {
		rec.At = s.now().UTC()
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO admin_audit (id, at, action, sub, role, target, detail, alert)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.At.UTC().Format(time.RFC3339Nano), rec.Action, rec.Sub,
		string(rec.Role), rec.Target, rec.Detail, boolToInt(rec.Alert))
	if err != nil {
		return AuditRecord{}, err
	}
	return rec, nil
}

// AuditLog returns the append-only audit log in insertion (chronological) order.
func (s *SQLAdminStore) AuditLog(ctx context.Context) ([]AuditRecord, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, at, action, sub, role, target, detail, alert FROM admin_audit ORDER BY seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditRecord
	for rows.Next() {
		var rec AuditRecord
		var at string
		var alert int
		if err := rows.Scan(&rec.ID, &at, &rec.Action, &rec.Sub, (*string)(&rec.Role),
			&rec.Target, &rec.Detail, &alert); err != nil {
			return nil, err
		}
		t, err := time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return nil, fmt.Errorf("admin store: corrupt audit at for %s: %w", rec.ID, err)
		}
		rec.At = t
		rec.Alert = alert != 0
		out = append(out, rec)
	}
	return out, rows.Err()
}

// SetBreakGlass installs the argon2id break-glass hash and resets its
// single-use state (VAL-RBAC-006).
func (s *SQLAdminStore) SetBreakGlass(ctx context.Context, hash string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO admin_breakglass (id, hash, used) VALUES (1, ?, 0)
		 ON CONFLICT(id) DO UPDATE SET hash = excluded.hash, used = 0`, hash)
	return err
}

// ConsumeBreakGlass verifies the presented credential and durably BURNS it —
// the single-use state survives restarts (VAL-RBAC-006).
func (s *SQLAdminStore) ConsumeBreakGlass(ctx context.Context, presented string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var hash string
	var used int
	err := s.db.QueryRowContext(ctx, `SELECT hash, used FROM admin_breakglass WHERE id = 1`).Scan(&hash, &used)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && hash == "") {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if used != 0 {
		return ErrBreakGlassSpent
	}
	if !verifyBreakGlass(hash, presented) {
		return errors.New("admin store: break-glass credential mismatch")
	}
	_, err = s.db.ExecContext(ctx, `UPDATE admin_breakglass SET used = 1 WHERE id = 1`)
	return err // burn on success (single-use)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---- fleet snapshot in SQLite (Memory persistence sink) ----------------------

// loadSnapshotDB restores the Memory state from the fleet_snapshot row at path.
// A missing file or absent row is a fresh start (nil), mirroring the JSON file
// path's semantics; the file is never created by a load.
func (m *Memory) loadSnapshotDB(path string) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	db, err := openStoreDB(path)
	if err != nil {
		return err
	}
	defer db.Close()
	var b []byte
	err = db.QueryRow(`SELECT state FROM fleet_snapshot WHERE id = 1`).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return m.LoadSnapshotBytes(b)
}

// writeSnapshotDB flushes the current snapshot into the fleet_snapshot row at
// path. The single-row transactional upsert replaces the JSON path's
// temp-file+rename atomicity; the same content-hash skip keeps an idle server
// IO-free. The connection is opened per flush — flushes are debounced (the
// storeFlushInterval ticker) and a lingering handle would hold the WAL open for
// no benefit.
func (m *Memory) writeSnapshotDB(path string) error {
	b, err := m.MarshalSnapshot()
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	m.persistMu.Lock()
	defer m.persistMu.Unlock()
	if m.lastSnapSet && sum == m.lastSnap {
		return nil // unchanged since last flush — skip the write
	}
	db, err := openStoreDB(path)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec(
		`INSERT INTO fleet_snapshot (id, state, updated_at) VALUES (1, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET state = excluded.state, updated_at = excluded.updated_at`,
		b, time.Now().UTC().Format(time.RFC3339Nano),
	); err != nil {
		return err
	}
	m.lastSnap = sum
	m.lastSnapSet = true
	return nil
}
