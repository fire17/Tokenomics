package store

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tokenomics/internal/wire"
)

// populate exercises one row of every persisted entity type so the round-trip
// covers the whole snapshot surface, not just the easy maps.
func populate(t *testing.T, m *Memory) {
	t.Helper()
	ctx := context.Background()
	if _, err := m.CreateDev(ctx, Dev{DevID: "dev-1", Name: "one", TeamID: "team-a", OS: "darwin", Arch: "arm64", AgentVer: "0.1.0", CLIVer: "0.1.0", Status: "active"}); err != nil {
		t.Fatalf("CreateDev: %v", err)
	}
	if err := m.GrantConsent(ctx, "dev-1", ScopeUsage); err != nil {
		t.Fatalf("GrantConsent: %v", err)
	}
	if err := m.SetDevHostname(ctx, "dev-1", "host-1"); err != nil {
		t.Fatalf("SetDevHostname: %v", err)
	}
	if _, err := m.UpsertReport(ctx, Report{
		DevID: "dev-1", Rev: "rev-1", GeneratedAt: time.Unix(1000, 0).UTC(),
		EffCurrent: 1.2, EffDesired: 1.5, DeltaRatio: 0.25,
		Fields: map[string]any{"usage.total": float64(42)},
		Usage:  []UsageRow{{Model: "sonnet", InputTokens: 10, OutputTokens: 20}},
		Raw:    []byte("VERBATIM-cr2-bytes"), // json:"-" — must survive restart
	}); err != nil {
		t.Fatalf("UpsertReport: %v", err)
	}
	if _, err := m.AddSkill("dev-1", "skill-a", "claude", []byte("skill body")); err != nil {
		t.Fatalf("AddSkill: %v", err)
	}
	if _, _, err := m.SaveConfig(ctx, "cfg", []byte(`{"b":2,"a":1}`), "admin"); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	if _, err := m.CreateApproval(ctx, Approval{Kind: OpOrgDefaultSet, ApprovedBy: "admin", Payload: map[string]string{"config_id": "x", "rev": "y"}}); err != nil {
		t.Fatalf("CreateApproval: %v", err)
	}
	if _, err := m.CreateAssignment(ctx, Assignment{Target: "dev:dev-1", ConfigID: "cfg", Rev: "y", Deploy: DeploySpec{Mode: "manual"}}); err != nil {
		t.Fatalf("CreateAssignment: %v", err)
	}
	if _, err := m.RecordDeploy(ctx, DeployRecord{AssignmentID: "asgn-1", Target: "dev:dev-1", ConfigID: "cfg", Rev: "y", Mode: "manual", Actor: "admin"}); err != nil {
		t.Fatalf("RecordDeploy: %v", err)
	}
	if _, err := m.CreateEnrollToken(ctx, "tok", "hash-abc", time.Unix(2000, 0).UTC(), "admin"); err != nil {
		t.Fatalf("CreateEnrollToken: %v", err)
	}
	if err := m.PutCert(ctx, DeviceCert{Serial: "ser-1", DevID: "dev-1", NotAfter: time.Unix(3000, 0).UTC(), IssuedAt: time.Unix(500, 0).UTC()}); err != nil {
		t.Fatalf("PutCert: %v", err)
	}
	if err := m.SetDesiredVersion(ctx, "dev-1", 7); err != nil {
		t.Fatalf("SetDesiredVersion: %v", err)
	}
	if err := m.SetDesired("dev-1", wire.DesiredState{SchemaVersion: "1", ConfigID: "cfg", Rev: "y", Version: 7, SignedBy: "sub-1"}); err != nil {
		t.Fatalf("SetDesired: %v", err)
	}
	if err := m.SetTrust(wire.TrustBundle{}); err != nil {
		t.Fatalf("SetTrust: %v", err)
	}
	if _, err := m.ApplyFriendAction(ctx, "dev-1", "dev-2", FriendActRequest); err != nil {
		t.Fatalf("ApplyFriendAction: %v", err)
	}
	if _, err := m.AppendAudit(ctx, "admin", "owner", "test.action", "dev-1", map[string]string{"k": "v"}); err != nil {
		t.Fatalf("AppendAudit: %v", err)
	}
}

// TestSnapshotRoundTrip proves the whole store survives a marshal→fresh-store→load
// cycle byte-for-byte, and spot-checks the fields most likely to be dropped.
func TestSnapshotRoundTrip(t *testing.T) {
	ctx := context.Background()
	s1, err := New()
	if err != nil {
		t.Fatal(err)
	}
	populate(t, s1)

	b, err := s1.MarshalSnapshot()
	if err != nil {
		t.Fatalf("MarshalSnapshot: %v", err)
	}

	// New() uses the same deterministic default key, so ciphertext blobs decrypt.
	s2, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.LoadSnapshotBytes(b); err != nil {
		t.Fatalf("LoadSnapshotBytes: %v", err)
	}

	// Snapshot fidelity: re-marshalling the loaded store yields identical bytes.
	b2, err := s2.MarshalSnapshot()
	if err != nil {
		t.Fatalf("MarshalSnapshot (reloaded): %v", err)
	}
	if !bytes.Equal(b, b2) {
		t.Fatalf("round-trip snapshot mismatch:\n want %s\n got  %s", b, b2)
	}

	// Report.Raw (json:"-") must survive.
	rep, err := s2.LatestReport(ctx, "dev-1")
	if err != nil {
		t.Fatalf("LatestReport: %v", err)
	}
	if string(rep.Raw) != "VERBATIM-cr2-bytes" {
		t.Fatalf("Raw lost across restart: %q", rep.Raw)
	}
	if len(rep.Usage) != 1 || rep.Usage[0].Model != "sonnet" {
		t.Fatalf("usage rows lost: %+v", rep.Usage)
	}

	// Encrypted skill blob decrypts to the original plaintext after reload.
	refs, err := s2.DevSkills(ctx, "dev-1")
	if err != nil || len(refs) != 1 {
		t.Fatalf("DevSkills: %v refs=%v", err, refs)
	}
	pt, err := s2.SkillContent(ctx, refs[0].SHA256)
	if err != nil {
		t.Fatalf("SkillContent: %v", err)
	}
	if string(pt) != "skill body" {
		t.Fatalf("skill blob corrupted across restart: %q", pt)
	}

	// Desired ETag recomputed on load and non-empty.
	_, etag, err := s2.Desired(ctx, "dev-1")
	if err != nil || etag == "" {
		t.Fatalf("Desired: %v etag=%q", err, etag)
	}
	if v, _ := s2.DesiredVersion(ctx, "dev-1"); v != 7 {
		t.Fatalf("DesiredVersion not preserved: %d", v)
	}

	// Audit chain intact after reload.
	if brokenAt, ok, err := s2.VerifyAuditChain(ctx); err != nil || !ok {
		t.Fatalf("audit chain broke across restart: brokenAt=%d ok=%v err=%v", brokenAt, ok, err)
	}
}

// TestApprovalExpirySurvivesRestart proves Approval.ExpiresAt round-trips AND is
// still enforced after a reload — a stale four-eyes op may not take effect.
func TestApprovalExpirySurvivesRestart(t *testing.T) {
	ctx := context.Background()
	s1, err := New()
	if err != nil {
		t.Fatal(err)
	}
	// Pin the clock in the past so CreateApproval stamps an already-expired window.
	past := time.Unix(1000, 0).UTC()
	s1.SetNow(func() time.Time { return past })
	appr, err := s1.CreateApproval(ctx, Approval{Kind: OpOrgDefaultClear, ApprovedBy: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	if appr.ExpiresAt.IsZero() {
		t.Fatal("expected a non-zero ExpiresAt (ApprovalTTL default)")
	}

	b, _ := s1.MarshalSnapshot()
	s2, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.LoadSnapshotBytes(b); err != nil {
		t.Fatal(err)
	}
	got, err := s2.Approval(ctx, appr.ID)
	if err != nil {
		t.Fatalf("Approval: %v", err)
	}
	if !got.ExpiresAt.Equal(appr.ExpiresAt) {
		t.Fatalf("ExpiresAt not preserved: want %v got %v", appr.ExpiresAt, got.ExpiresAt)
	}
	// Co-sign now (real clock, well past the pinned expiry) → refused as expired.
	if _, err := s2.ResolveApproval(ctx, appr.ID, "bob", "approve"); err != ErrApprovalExpired {
		t.Fatalf("expired approval should refuse co-sign: got %v", err)
	}
}

// TestLoadSnapshotFile_MissingEmptyCorrupt proves the load path tolerates a
// missing, empty, or corrupt file without bricking the store.
func TestLoadSnapshotFile_MissingEmptyCorrupt(t *testing.T) {
	dir := t.TempDir()
	s, err := New()
	if err != nil {
		t.Fatal(err)
	}
	// Missing file → no error, fresh start.
	if err := s.LoadSnapshotFile(filepath.Join(dir, "nope.json")); err != nil {
		t.Fatalf("missing file should be tolerated: %v", err)
	}
	// Empty file → no error.
	empty := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.LoadSnapshotFile(empty); err != nil {
		t.Fatalf("empty file should be tolerated: %v", err)
	}
	// Corrupt file → error surfaced, but the store stays usable.
	corrupt := filepath.Join(dir, "corrupt.json")
	if err := os.WriteFile(corrupt, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.LoadSnapshotFile(corrupt); err == nil {
		t.Fatal("corrupt file should return an error the caller logs+tolerates")
	}
	if _, err := s.CreateDev(context.Background(), Dev{DevID: "dev-x"}); err != nil {
		t.Fatalf("store unusable after corrupt load: %v", err)
	}
}

// TestWriteSnapshotFile_AtomicAndSkipUnchanged proves the write is atomic
// (temp+rename, no leftover .tmp) and that an unchanged store skips the disk write.
func TestWriteSnapshotFile_AtomicAndSkipUnchanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "store.json")
	s, err := New()
	if err != nil {
		t.Fatal(err)
	}
	populate(t, s)
	if err := s.WriteSnapshotFile(path); err != nil {
		t.Fatalf("WriteSnapshotFile: %v", err)
	}
	fi1, err := os.Stat(path)
	if err != nil {
		t.Fatalf("snapshot not written: %v", err)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf(".tmp not cleaned up by rename")
	}
	// Second write with no mutation must be skipped (same size/modtime, no rewrite).
	time.Sleep(10 * time.Millisecond)
	if err := s.WriteSnapshotFile(path); err != nil {
		t.Fatalf("WriteSnapshotFile (unchanged): %v", err)
	}
	fi2, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !fi2.ModTime().Equal(fi1.ModTime()) {
		t.Fatalf("unchanged snapshot was rewritten (modtime moved): %v -> %v", fi1.ModTime(), fi2.ModTime())
	}
	// A mutation makes the next write land.
	if _, err := s.CreateDev(context.Background(), Dev{DevID: "dev-2"}); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteSnapshotFile(path); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if !bytes.Contains(b, []byte("dev-2")) {
		t.Fatal("post-mutation snapshot missing the new device")
	}
}

// TestFileRoundTripViaStartPersistence proves the on-disk file written by the
// background flusher reloads into an equivalent fresh store.
func TestFileRoundTripViaStartPersistence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "store.json")
	s1, err := New()
	if err != nil {
		t.Fatal(err)
	}
	populate(t, s1)
	if err := s1.WriteSnapshotFile(path); err != nil {
		t.Fatal(err)
	}
	s2, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.LoadSnapshotFile(path); err != nil {
		t.Fatalf("LoadSnapshotFile: %v", err)
	}
	want, _ := s1.MarshalSnapshot()
	got, _ := s2.MarshalSnapshot()
	if !bytes.Equal(want, got) {
		t.Fatal("file round-trip mismatch")
	}
}

// TestStartPersistenceFinalFlush proves cancelling the context triggers the final
// flush so a clean shutdown never loses the last mutations.
func TestStartPersistenceFinalFlush(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "store.json")
	s, err := New()
	if err != nil {
		t.Fatal(err)
	}
	populate(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	// Long interval so the ONLY write is the ctx.Done() final flush.
	s.StartPersistence(ctx, path, time.Hour, func(err error) { t.Errorf("flush error: %v", err) })
	cancel()
	// Poll for the file the flusher goroutine writes on ctx.Done().
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("final flush did not write the snapshot on ctx cancel")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestMessageCursorMonotonicAcrossRestart proves the fleet-global pull_seq cursor
// survives a MessageDB reopen and never reissues a seq (VAL-MSG-CURSOR-001): the
// messages DB is already durable SQLite, so the durable-store work must NOT break
// it. Rows persist, and a post-restart append advances the cursor strictly past the
// pre-restart high-water.
func TestMessageCursorMonotonicAcrossRestart(t *testing.T) {
	ctx := context.Background()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 3)
	}
	path := filepath.Join(t.TempDir(), "messages.db")
	thread := ThreadAdmin("dev-alice")

	db1, err := OpenMessageDB(path, key)
	if err != nil {
		t.Fatalf("OpenMessageDB: %v", err)
	}
	for _, u := range []string{"m1", "m2", "m3"} {
		if _, err := db1.Append(ctx, wire.Message{ThreadID: thread, From: "admin", Kind: wire.KindChat, Body: []byte(u), ClientUUID: u}); err != nil {
			t.Fatalf("Append %s: %v", u, err)
		}
	}
	page, next, err := db1.Since(ctx, "dev-alice", 0, 100)
	if err != nil || len(page) != 3 {
		t.Fatalf("pre-restart Since: len=%d next=%d err=%v", len(page), next, err)
	}
	if err := db1.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Reopen the SAME file — durable rows + cursor high-water must be intact.
	db2, err := OpenMessageDB(path, key)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer db2.Close()
	reload, _, err := db2.Since(ctx, "dev-alice", 0, 100)
	if err != nil || len(reload) != 3 {
		t.Fatalf("post-restart rows not persisted: len=%d err=%v", len(reload), err)
	}
	// A new append after restart must get a cursor strictly beyond the pre-restart
	// high-water — never a reissued seq.
	if _, err := db2.Append(ctx, wire.Message{ThreadID: thread, From: "admin", Kind: wire.KindChat, Body: []byte("m4"), ClientUUID: "m4"}); err != nil {
		t.Fatalf("post-restart Append: %v", err)
	}
	page2, next2, err := db2.Since(ctx, "dev-alice", next, 100)
	if err != nil || len(page2) != 1 || page2[0].ClientUUID != "m4" {
		t.Fatalf("post-restart Since from cursor: page=%v next2=%d err=%v", page2, next2, err)
	}
	if next2 <= next {
		t.Fatalf("pull_seq not monotonic across restart: pre=%d post=%d", next, next2)
	}
}
