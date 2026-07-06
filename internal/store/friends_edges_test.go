package store

// Authoritative per-dev edge projection + central offboarding purge
// (W-FRIEND-EDGE): FriendEdgesFor backs the GET /v1/friends route
// (VAL-FRIEND-010/014) and PurgeDevRelations backs the revoke/offboard flow
// (VAL-FRIEND-015/016).

import (
	"context"
	"testing"
)

// seedRelations builds a small relation world around dev-a:
//
//	a→b  pending (a requested)
//	a↔c  accepted
//	a→d  blocked (a is the blocker)
//	e→a  blocked (a is the blocked party)
func seedRelations(t *testing.T) *Memory {
	t.Helper()
	m := newFriendMem(t)
	mustApply(t, m, "dev-a", "dev-b", FriendActRequest)
	mustApply(t, m, "dev-a", "dev-c", FriendActRequest)
	mustApply(t, m, "dev-c", "dev-a", FriendActAccept)
	mustApply(t, m, "dev-a", "dev-d", FriendActBlock)
	mustApply(t, m, "dev-e", "dev-a", FriendActBlock)
	return m
}

// TestFriendEdgesFor_ProjectionAndPrivacy: the projection carries exactly the
// server-applied rows — pending with RequestedBy, accepted, and the dev's OWN
// outgoing blocks — sorted by PeerID, and NEVER a block against the dev
// (no blocked_in, VAL-FRIEND-010/014).
func TestFriendEdgesFor_ProjectionAndPrivacy(t *testing.T) {
	ctx := context.Background()
	m := seedRelations(t)

	got, err := m.FriendEdgesFor(ctx, "dev-a")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("dev-a edge set = %+v, want 3 rows (b pending, c accepted, d blocked)", got)
	}
	if got[0].PeerID != "dev-b" || got[0].State != "pending" || got[0].RequestedBy != "dev-a" {
		t.Fatalf("row 0 = %+v, want dev-b pending requested_by=dev-a", got[0])
	}
	if got[1].PeerID != "dev-c" || got[1].State != "accepted" {
		t.Fatalf("row 1 = %+v, want dev-c accepted", got[1])
	}
	if got[2].PeerID != "dev-d" || got[2].State != "blocked" || got[2].UpdatedAt.IsZero() {
		t.Fatalf("row 2 = %+v, want dev-d blocked with a block timestamp", got[2])
	}
	for _, e := range got {
		if e.PeerID == "dev-e" {
			t.Fatalf("blocked_in leaked: dev-e (who blocked dev-a) appears in dev-a's view: %+v", e)
		}
	}

	// The peer side of a pending edge derives pending_in from RequestedBy.
	gotB, err := m.FriendEdgesFor(ctx, "dev-b")
	if err != nil {
		t.Fatal(err)
	}
	if len(gotB) != 1 || gotB[0].PeerID != "dev-a" || gotB[0].State != "pending" || gotB[0].RequestedBy != "dev-a" {
		t.Fatalf("dev-b edge set = %+v, want [dev-a pending requested_by=dev-a]", gotB)
	}

	// The blocker's own view carries its outgoing block.
	gotE, err := m.FriendEdgesFor(ctx, "dev-e")
	if err != nil {
		t.Fatal(err)
	}
	if len(gotE) != 1 || gotE[0].PeerID != "dev-a" || gotE[0].State != "blocked" {
		t.Fatalf("dev-e edge set = %+v, want [dev-a blocked]", gotE)
	}
}

// TestFriendEdgesFor_EmptyIsConcrete: a dev with no relations reads an empty,
// non-nil set (the route marshals a concrete [] — stable wire shape).
func TestFriendEdgesFor_EmptyIsConcrete(t *testing.T) {
	m := newFriendMem(t)
	got, err := m.FriendEdgesFor(context.Background(), "dev-lonely")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("empty edge set = %#v, want concrete empty slice", got)
	}
}

// TestPurgeDevRelations_BothDirectionsBothRoles: purging dev-a removes every
// friend edge incident to it (either side) and every blocks row where it is
// blocker OR blocked (VAL-FRIEND-015/016), leaving other devs' unrelated
// relations intact; a re-purge is an idempotent no-op.
func TestPurgeDevRelations_BothDirectionsBothRoles(t *testing.T) {
	ctx := context.Background()
	m := seedRelations(t)
	// An unrelated relation that must SURVIVE the purge.
	mustApply(t, m, "dev-b", "dev-c", FriendActRequest)

	edges, blocks, err := m.PurgeDevRelations(ctx, "dev-a")
	if err != nil {
		t.Fatal(err)
	}
	if edges != 2 || blocks != 2 {
		t.Fatalf("purge counts = (%d edges, %d blocks), want (2, 2)", edges, blocks)
	}

	for _, dev := range []string{"dev-b", "dev-c", "dev-d", "dev-e"} {
		rows, err := m.FriendEdgesFor(ctx, dev)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range rows {
			if e.PeerID == "dev-a" {
				t.Fatalf("%s still sees dev-a after purge: %+v", dev, e)
			}
		}
	}
	if ok, _ := m.IsBlocked(ctx, "dev-a", "dev-d"); ok {
		t.Fatal("blocker-role row (a→d) survived the purge")
	}
	if ok, _ := m.IsBlocked(ctx, "dev-e", "dev-a"); ok {
		t.Fatal("blocked-role row (e→a) survived the purge")
	}
	// The unrelated b→c pending edge survives.
	if _, err := m.FriendEdge(ctx, "dev-b", "dev-c"); err != nil {
		t.Fatalf("unrelated edge b-c was purged: %v", err)
	}

	// Idempotent re-purge.
	edges, blocks, err = m.PurgeDevRelations(ctx, "dev-a")
	if err != nil || edges != 0 || blocks != 0 {
		t.Fatalf("re-purge = (%d, %d, %v), want (0, 0, nil)", edges, blocks, err)
	}
}
