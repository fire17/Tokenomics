package store

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Compile-time: the SQLite backend is a real AdminStore drop-in (SEAM-STORE).
var _ AdminStore = (*SQLAdminStore)(nil)

// TestSeamStore_AdminAndFleetSurviveRestart is the VAL-SEAM-STORE-001 Evidence
// test: it writes admin state (owner bootstrap, role/teams elevation, audit,
// break-glass) AND fleet state (one row of every persisted entity, via the
// persist_test populate helper) into one SQLite SEAM-STORE file, tears every
// handle down (the process-restart seam), recreates both stores from the backing
// DB, and asserts the state persists intact — including the break-glass
// single-use burn, which must hold ACROSS restarts or the credential would be
// reusable by bouncing the server.
func TestSeamStore_AdminAndFleetSurviveRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "seamstore.db")
	clock := func() time.Time { return time.Unix(1_700_000_000, 0).UTC() }

	// ---- phase 1: first process — write admin + fleet state ----------------
	as, err := NewSQLAdminStore(path)
	if err != nil {
		t.Fatalf("NewSQLAdminStore: %v", err)
	}
	as.SetNow(clock)
	owner, err := as.BootstrapOwner(ctx, "owner@corp.test", "owner@corp.test")
	if err != nil {
		t.Fatalf("BootstrapOwner: %v", err)
	}
	if owner.Role != RoleOwner {
		t.Fatalf("bootstrap role = %q, want %q", owner.Role, RoleOwner)
	}
	alice, created, err := as.UpsertAdmin(ctx, "alice@corp.test", "alice@corp.test")
	if err != nil || !created {
		t.Fatalf("UpsertAdmin(alice) = %+v created=%v err=%v", alice, created, err)
	}
	if alice.Role != RoleViewer {
		t.Fatalf("new admin role = %q, want least-privilege %q", alice.Role, RoleViewer)
	}
	if err := as.SetAdminRole(ctx, "alice@corp.test", RoleTeamAdmin); err != nil {
		t.Fatalf("SetAdminRole: %v", err)
	}
	if err := as.SetAdminTeams(ctx, "alice@corp.test", []string{"team-a", "team-b"}); err != nil {
		t.Fatalf("SetAdminTeams: %v", err)
	}
	for _, rec := range []AuditRecord{
		{Action: "bootstrap.owner", Sub: "owner@corp.test", Role: RoleOwner, Detail: "first-owner bootstrap", Alert: true},
		{Action: "POST /v1/freeze", Sub: "alice@corp.test", Role: RoleTeamAdmin, Target: "team:team-a"},
	} {
		if _, err := as.AppendAudit(ctx, rec); err != nil {
			t.Fatalf("AppendAudit(%s): %v", rec.Action, err)
		}
	}
	hash, err := HashBreakGlass("open-sesame")
	if err != nil {
		t.Fatalf("HashBreakGlass: %v", err)
	}
	if err := as.SetBreakGlass(ctx, hash); err != nil {
		t.Fatalf("SetBreakGlass: %v", err)
	}

	m1, err := New()
	if err != nil {
		t.Fatal(err)
	}
	populate(t, m1) // one row of every persisted fleet entity (persist_test.go)
	wantSnap, err := m1.MarshalSnapshot()
	if err != nil {
		t.Fatalf("MarshalSnapshot: %v", err)
	}
	if err := m1.WriteSnapshotFile(path); err != nil { // .db ⇒ SQLite fleet_snapshot row
		t.Fatalf("WriteSnapshotFile(db): %v", err)
	}
	if err := as.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// ---- phase 2: restart — recreate both stores from the backing DB -------
	as2, err := NewSQLAdminStore(path)
	if err != nil {
		t.Fatalf("reopen NewSQLAdminStore: %v", err)
	}
	admins, err := as2.Admins(ctx)
	if err != nil {
		t.Fatalf("Admins: %v", err)
	}
	if len(admins) != 2 || admins[0].Sub != "alice@corp.test" || admins[1].Sub != "owner@corp.test" {
		t.Fatalf("admins after restart = %+v, want [alice owner] sorted by sub", admins)
	}
	got := admins[0]
	if got.Role != RoleTeamAdmin || len(got.Teams) != 2 || got.Teams[0] != "team-a" || got.Teams[1] != "team-b" {
		t.Fatalf("alice after restart = %+v, want TeamAdmin over [team-a team-b]", got)
	}
	if !got.CreatedAt.Equal(clock()) {
		t.Fatalf("alice CreatedAt = %v, want clock-pinned %v", got.CreatedAt, clock())
	}
	if admins[1].Role != RoleOwner {
		t.Fatalf("owner role after restart = %q", admins[1].Role)
	}
	if _, err := as2.BootstrapOwner(ctx, "mallory@corp.test", ""); !errors.Is(err, ErrBootstrapClosed) {
		t.Fatalf("bootstrap window after restart: err = %v, want ErrBootstrapClosed", err)
	}
	log, err := as2.AuditLog(ctx)
	if err != nil {
		t.Fatalf("AuditLog: %v", err)
	}
	if len(log) != 2 || log[0].Action != "bootstrap.owner" || log[1].Action != "POST /v1/freeze" {
		t.Fatalf("audit log after restart = %+v, want the 2 records in append order", log)
	}
	if log[0].ID == "" || !log[0].Alert || log[1].Target != "team:team-a" {
		t.Fatalf("audit fields lost across restart: %+v", log)
	}
	if err := as2.ConsumeBreakGlass(ctx, "wrong-credential"); err == nil ||
		errors.Is(err, ErrNotFound) || errors.Is(err, ErrBreakGlassSpent) {
		t.Fatalf("wrong credential: err = %v, want plain mismatch", err)
	}
	if err := as2.ConsumeBreakGlass(ctx, "open-sesame"); err != nil {
		t.Fatalf("ConsumeBreakGlass after restart: %v", err)
	}
	if err := as2.ConsumeBreakGlass(ctx, "open-sesame"); !errors.Is(err, ErrBreakGlassSpent) {
		t.Fatalf("second consume: err = %v, want ErrBreakGlassSpent", err)
	}

	m2, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := m2.LoadSnapshotFile(path); err != nil { // .db ⇒ SQLite fleet_snapshot row
		t.Fatalf("LoadSnapshotFile(db): %v", err)
	}
	gotSnap, err := m2.MarshalSnapshot()
	if err != nil {
		t.Fatalf("MarshalSnapshot (reloaded): %v", err)
	}
	if !bytes.Equal(wantSnap, gotSnap) {
		t.Fatalf("fleet state changed across DB restart:\n want %s\n got  %s", wantSnap, gotSnap)
	}
	// Spot-check the fields most likely to be dropped by a lossy snapshot.
	rep, err := m2.LatestReport(ctx, "dev-1")
	if err != nil || string(rep.Raw) != "VERBATIM-cr2-bytes" {
		t.Fatalf("Report.Raw across DB restart: %v raw=%q", err, rep.Raw)
	}
	if v, _ := m2.DesiredVersion(ctx, "dev-1"); v != 7 {
		t.Fatalf("DesiredVersion across DB restart = %d, want 7", v)
	}
	if err := as2.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// ---- phase 3: second restart — the break-glass burn is durable ---------
	as3, err := NewSQLAdminStore(path)
	if err != nil {
		t.Fatalf("re-reopen NewSQLAdminStore: %v", err)
	}
	defer as3.Close()
	if err := as3.ConsumeBreakGlass(ctx, "open-sesame"); !errors.Is(err, ErrBreakGlassSpent) {
		t.Fatalf("consume after second restart: err = %v, want ErrBreakGlassSpent (burn must persist)", err)
	}
}

// TestSQLAdminStore_Semantics pins the interface contracts the handlers rely on:
// idempotent upsert with email refresh, keyed ErrNotFound misses, and the
// unknown-role refusal.
func TestSQLAdminStore_Semantics(t *testing.T) {
	ctx := context.Background()
	s, err := NewSQLAdminStore(filepath.Join(t.TempDir(), "admin.sqlite"))
	if err != nil {
		t.Fatalf("NewSQLAdminStore: %v", err)
	}
	defer s.Close()

	if _, err := s.Admin(ctx, "ghost"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Admin(ghost) err = %v, want ErrNotFound", err)
	}
	if err := s.SetAdminRole(ctx, "ghost", RoleAdmin); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetAdminRole(ghost) err = %v, want ErrNotFound", err)
	}
	if err := s.SetAdminTeams(ctx, "ghost", []string{"t"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetAdminTeams(ghost) err = %v, want ErrNotFound", err)
	}
	if err := s.ConsumeBreakGlass(ctx, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ConsumeBreakGlass with none installed err = %v, want ErrNotFound", err)
	}

	if _, created, err := s.UpsertAdmin(ctx, "bob", "bob@corp.test"); err != nil || !created {
		t.Fatalf("first upsert created=%v err=%v", created, err)
	}
	again, created, err := s.UpsertAdmin(ctx, "bob", "robert@corp.test")
	if err != nil || created {
		t.Fatalf("second upsert created=%v err=%v, want existing row", created, err)
	}
	if again.Email != "robert@corp.test" {
		t.Fatalf("email not refreshed on upsert: %q", again.Email)
	}
	if n, _ := s.CountAdmins(ctx); n != 1 {
		t.Fatalf("CountAdmins = %d, want 1 (upsert must not duplicate)", n)
	}
	if err := s.SetAdminRole(ctx, "bob", Role("Sudoer")); err == nil {
		t.Fatal("unknown role accepted — must be refused, not persisted")
	}
	if a, _ := s.Admin(ctx, "bob"); a.Role != RoleViewer {
		t.Fatalf("role after refused elevation = %q, want untouched %q", a.Role, RoleViewer)
	}
}

// TestMemory_SQLiteSnapshotFreshStart pins the fresh-start semantics: loading a
// snapshot from an absent .db is a silent no-op that must NOT create the file
// (the flusher creates it on first write, like the JSON path).
func TestMemory_SQLiteSnapshotFreshStart(t *testing.T) {
	m, err := New()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "absent.db")
	if err := m.LoadSnapshotFile(path); err != nil {
		t.Fatalf("LoadSnapshotFile(absent db) = %v, want nil fresh start", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("load created %s — a read must not create the store file", path)
	}
}

func TestIsSQLitePath(t *testing.T) {
	for path, want := range map[string]bool{
		"fleet.db":          true,
		"/x/y/Admin.SQLITE": true,
		"state.sqlite3":     true,
		"snapshot.json":     false,
		"tokenomicsd-admin": false,
		"weird.db.json":     false,
		"":                  false,
	} {
		if got := IsSQLitePath(path); got != want {
			t.Errorf("IsSQLitePath(%q) = %v, want %v", path, got, want)
		}
	}
}
