package store

import (
	"context"
	"testing"
)

// PutRelease is the ceremony-published release-row writer (revamp B3): the offline
// ROOT sign ceremony hands the server a signed pointer, the server verifies it and
// PutReleases the row; a later deploy reads it back. These prove the store contract
// directly: round-trip, required-field rejects, and durable-snapshot survival.

func sampleRelease() Release {
	return Release{Version: "v9.9.9", SHA256: "deadbeef", Sig: []byte{1, 2, 3, 4}, Ring: "stable"}
}

// TestPutRelease_RoundTrip: a stored release reads back identical.
func TestPutRelease_RoundTrip(t *testing.T) {
	ctx := context.Background()
	m, err := New()
	if err != nil {
		t.Fatal(err)
	}
	rel := sampleRelease()
	if err := m.PutRelease(ctx, rel); err != nil {
		t.Fatalf("PutRelease: %v", err)
	}
	got, err := m.Release(ctx, "v9.9.9")
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if got.Version != rel.Version || got.SHA256 != rel.SHA256 || got.Ring != rel.Ring || string(got.Sig) != string(rel.Sig) {
		t.Fatalf("round-trip = %+v, want %+v", got, rel)
	}
	// Upsert-by-version: a second Put with the same version replaces the row.
	rel2 := rel
	rel2.SHA256 = "cafef00d"
	if err := m.PutRelease(ctx, rel2); err != nil {
		t.Fatalf("PutRelease upsert: %v", err)
	}
	if got, _ := m.Release(ctx, "v9.9.9"); got.SHA256 != "cafef00d" {
		t.Fatalf("upsert sha = %q, want cafef00d", got.SHA256)
	}
}

// TestPutRelease_RequiredFieldRejects: missing version/sha256/sig is refused and
// nothing is stored.
func TestPutRelease_RequiredFieldRejects(t *testing.T) {
	ctx := context.Background()
	m, err := New()
	if err != nil {
		t.Fatal(err)
	}
	bad := []Release{
		{Version: "", SHA256: "x", Sig: []byte{1}, Ring: "r"},  // no version
		{Version: "v1", SHA256: "", Sig: []byte{1}, Ring: "r"}, // no sha256
		{Version: "v1", SHA256: "x", Sig: nil, Ring: "r"},      // no ROOT sig
		{Version: "v1", SHA256: "x", Sig: []byte{}, Ring: "r"}, // empty ROOT sig
	}
	for i, r := range bad {
		if err := m.PutRelease(ctx, r); err == nil {
			t.Fatalf("case %d: PutRelease accepted an incomplete release %+v", i, r)
		}
	}
	if _, err := m.Release(ctx, "v1"); err != ErrNotFound {
		t.Fatalf("a rejected release leaked into the store (err=%v)", err)
	}
}

// TestPutRelease_SurvivesSnapshot: a published release is captured by the durable
// snapshot and reads back after a fresh-store reload (restart-safe).
func TestPutRelease_SurvivesSnapshot(t *testing.T) {
	ctx := context.Background()
	s1, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := s1.PutRelease(ctx, sampleRelease()); err != nil {
		t.Fatalf("PutRelease: %v", err)
	}
	b, err := s1.MarshalSnapshot()
	if err != nil {
		t.Fatalf("MarshalSnapshot: %v", err)
	}
	s2, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.LoadSnapshotBytes(b); err != nil {
		t.Fatalf("LoadSnapshotBytes: %v", err)
	}
	got, err := s2.Release(ctx, "v9.9.9")
	if err != nil {
		t.Fatalf("release lost across restart: %v", err)
	}
	if got.Version != "v9.9.9" || string(got.Sig) != string([]byte{1, 2, 3, 4}) {
		t.Fatalf("restored release = %+v, want the published row", got)
	}
}
