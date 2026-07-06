package store

// RES-FRIEND substrate tests: the pure FriendTransition mirror table (pinned
// cell-for-cell by testdata/friend_transition_table.golden — VAL-FRIEND-005/006
// core surface + the assignment's "Transition table golden"), the sole-applier
// ApplyFriendAction edge mutation, the directed blocks relation (VAL-FRIEND-008),
// and the block-privacy silent drop.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"tokenomics/internal/core/testutil/goldentest"
)

// renderFriendTable renders every (state, action) cell — 5×7 = 35 — so the
// golden pins the WHOLE table: legal results, illegal refusals, and the exact
// error text. Any semantic drift on either side of the social↔spine mirror
// fails the diff.
func renderFriendTable() string {
	var b strings.Builder
	b.WriteString("# FriendTransition(cur, action) — the full 5-state × 7-action table.\n")
	b.WriteString("# Spine-local mirror of social's pure Transition (RES-FRIEND; mirrors-not-imports).\n")
	for _, st := range FriendStates {
		for _, act := range FriendActions {
			next, err := FriendTransition(st, act)
			if err != nil {
				fmt.Fprintf(&b, "%-11s | %-8s => ERR %v\n", st, act, err)
			} else {
				fmt.Fprintf(&b, "%-11s | %-8s => %s\n", st, act, next)
			}
		}
	}
	return b.String()
}

func TestFriendTransition_TableGolden(t *testing.T) {
	// Routed through the single repo helper (VAL-GOLDEN-001); this golden predates
	// the testdata/golden layout, so it is compared in place via AssertFile.
	goldentest.AssertFile(t, []byte(renderFriendTable()), filepath.Join("testdata", "friend_transition_table.golden"))
}

func TestFriendTransition_PureTotalAndErrorKinds(t *testing.T) {
	// Pure: same cell twice → identical result.
	for _, st := range FriendStates {
		for _, act := range FriendActions {
			n1, e1 := FriendTransition(st, act)
			n2, e2 := FriendTransition(st, act)
			if n1 != n2 || (e1 == nil) != (e2 == nil) {
				t.Fatalf("FriendTransition(%s,%s) not pure", st, act)
			}
			// Total: every legal result is a member of the state set.
			if e1 == nil {
				found := false
				for _, s := range FriendStates {
					if n1 == s {
						found = true
					}
				}
				if !found {
					t.Fatalf("FriendTransition(%s,%s) => %q outside the state set", st, act, n1)
				}
				continue
			}
			// Every refusal from a KNOWN verb wraps ErrFriendIllegal.
			if !errors.Is(e1, ErrFriendIllegal) {
				t.Fatalf("FriendTransition(%s,%s) error %v does not wrap ErrFriendIllegal", st, act, e1)
			}
		}
	}
	// A verb outside the 7-action table wraps ErrFriendUnknownAction.
	if _, err := FriendTransition(FriendStranger, FriendAction("poke")); !errors.Is(err, ErrFriendUnknownAction) {
		t.Fatalf("unknown verb error = %v, want ErrFriendUnknownAction", err)
	}
}

func newFriendMem(t *testing.T) *Memory {
	t.Helper()
	m, err := New()
	if err != nil {
		t.Fatal(err)
	}
	m.SetNow(func() time.Time { return time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC) })
	return m
}

// TestApplyFriendAction_Lifecycle drives request→accept→unfriend and asserts
// the authoritative edge after every server-applied transition (VAL-FRIEND-005).
func TestApplyFriendAction_Lifecycle(t *testing.T) {
	ctx := context.Background()
	m := newFriendMem(t)

	// devA requests devB → pending, RequestedBy=A.
	res, err := m.ApplyFriendAction(ctx, "dev-a", "dev-b", FriendActRequest)
	if err != nil || !res.Applied || res.State != FriendPendingOut {
		t.Fatalf("request: res=%+v err=%v", res, err)
	}
	e, err := m.FriendEdge(ctx, "dev-b", "dev-a") // order-insensitive read
	if err != nil {
		t.Fatalf("edge after request: %v", err)
	}
	if e.State != EdgeStatePending || e.RequestedBy != "dev-a" || e.A != "dev-a" || e.B != "dev-b" {
		t.Fatalf("edge after request = %+v", e)
	}

	// devB accepts → accepted.
	res, err = m.ApplyFriendAction(ctx, "dev-b", "dev-a", FriendActAccept)
	if err != nil || !res.Applied || res.State != FriendAccepted {
		t.Fatalf("accept: res=%+v err=%v", res, err)
	}
	if e, _ = m.FriendEdge(ctx, "dev-a", "dev-b"); e.State != EdgeStateAccepted {
		t.Fatalf("edge after accept = %+v", e)
	}

	// devA unfriends → edge gone.
	res, err = m.ApplyFriendAction(ctx, "dev-a", "dev-b", FriendActUnfriend)
	if err != nil || !res.Applied || res.State != FriendStranger {
		t.Fatalf("unfriend: res=%+v err=%v", res, err)
	}
	if _, err = m.FriendEdge(ctx, "dev-a", "dev-b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("edge after unfriend: err=%v, want ErrNotFound", err)
	}
}

// TestApplyFriendAction_IllegalLeavesEdgeUnmutated is the VAL-FRIEND-006 core
// surface: the table's refusal produces no write at all.
func TestApplyFriendAction_IllegalLeavesEdgeUnmutated(t *testing.T) {
	ctx := context.Background()
	m := newFriendMem(t)

	// accept with no pending request → illegal, no edge created.
	if _, err := m.ApplyFriendAction(ctx, "dev-a", "dev-b", FriendActAccept); !errors.Is(err, ErrFriendIllegal) {
		t.Fatalf("accept from stranger err = %v", err)
	}
	if _, err := m.FriendEdge(ctx, "dev-a", "dev-b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("edge exists after illegal accept: %v", err)
	}

	// From a real pending edge: the REQUESTER cannot accept their own request,
	// and the row must be byte-identical afterwards (no partial write).
	if _, err := m.ApplyFriendAction(ctx, "dev-a", "dev-b", FriendActRequest); err != nil {
		t.Fatal(err)
	}
	before, _ := m.FriendEdge(ctx, "dev-a", "dev-b")
	if _, err := m.ApplyFriendAction(ctx, "dev-a", "dev-b", FriendActAccept); !errors.Is(err, ErrFriendIllegal) {
		t.Fatalf("self-accept err = %v", err)
	}
	after, _ := m.FriendEdge(ctx, "dev-a", "dev-b")
	if before != after {
		t.Fatalf("illegal action mutated the edge: %+v → %+v", before, after)
	}
}

// TestApplyFriendAction_DeclineAndCancel: pending edges are removed by the
// correct side and only the correct side.
func TestApplyFriendAction_DeclineAndCancel(t *testing.T) {
	ctx := context.Background()
	m := newFriendMem(t)

	// decline by the target removes the edge.
	mustApply(t, m, "dev-a", "dev-b", FriendActRequest)
	if _, err := m.ApplyFriendAction(ctx, "dev-a", "dev-b", FriendActDecline); !errors.Is(err, ErrFriendIllegal) {
		t.Fatalf("requester decline err = %v, want illegal", err) // wrong side
	}
	mustApply(t, m, "dev-b", "dev-a", FriendActDecline)
	if _, err := m.FriendEdge(ctx, "dev-a", "dev-b"); !errors.Is(err, ErrNotFound) {
		t.Fatal("edge survived decline")
	}

	// cancel by the requester withdraws it.
	mustApply(t, m, "dev-a", "dev-b", FriendActRequest)
	if _, err := m.ApplyFriendAction(ctx, "dev-b", "dev-a", FriendActCancel); !errors.Is(err, ErrFriendIllegal) {
		t.Fatalf("target cancel err = %v, want illegal", err) // wrong side
	}
	mustApply(t, m, "dev-a", "dev-b", FriendActCancel)
	if _, err := m.FriendEdge(ctx, "dev-a", "dev-b"); !errors.Is(err, ErrNotFound) {
		t.Fatal("edge survived cancel")
	}
}

// TestApplyFriendAction_BlockIsDirectedAndSeparate is the VAL-FRIEND-008 core
// surface: block writes exactly one directed blocks row; friends.state never
// holds a value outside {pending,accepted}.
func TestApplyFriendAction_BlockIsDirectedAndSeparate(t *testing.T) {
	ctx := context.Background()
	m := newFriendMem(t)

	// From an accepted friendship, devA blocks devB.
	mustApply(t, m, "dev-a", "dev-b", FriendActRequest)
	mustApply(t, m, "dev-b", "dev-a", FriendActAccept)
	res := mustApply(t, m, "dev-a", "dev-b", FriendActBlock)
	if res.State != FriendBlocked {
		t.Fatalf("block state = %s", res.State)
	}

	// Exactly the directed row (blocker=A, blocked=B); never the reverse.
	if ok, _ := m.IsBlocked(ctx, "dev-a", "dev-b"); !ok {
		t.Fatal("blocks(dev-a, dev-b) missing")
	}
	if ok, _ := m.IsBlocked(ctx, "dev-b", "dev-a"); ok {
		t.Fatal("blocks relation is not directed: reverse row exists")
	}
	// White-box exactness: one blocker, one blocked entry in the whole relation.
	m.mu.RLock()
	_, hasRow := m.blocks["dev-a"]["dev-b"]
	if len(m.blocks) != 1 || len(m.blocks["dev-a"]) != 1 || !hasRow {
		m.mu.RUnlock()
		t.Fatalf("blocks relation = %v, want exactly {dev-a:{dev-b}}", m.blocks)
	}
	m.mu.RUnlock()

	// The friends edge never carries a "blocked" state — here it is dropped.
	if _, err := m.FriendEdge(ctx, "dev-a", "dev-b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("friends edge after block: err=%v, want ErrNotFound", err)
	}
	assertFriendStatesLegal(t, m)
}

// TestApplyFriendAction_BlockPrivacySilentDrop: a request from a dev the TARGET
// has blocked is accepted-but-never-resolved — Applied=false, nil error, zero
// mutation — so the sender cannot detect the block and the blocker never sees
// a pending row (202-never-resolve).
func TestApplyFriendAction_BlockPrivacySilentDrop(t *testing.T) {
	ctx := context.Background()
	m := newFriendMem(t)

	mustApply(t, m, "dev-b", "dev-a", FriendActBlock)

	res, err := m.ApplyFriendAction(ctx, "dev-a", "dev-b", FriendActRequest)
	if err != nil {
		t.Fatalf("silent drop must not error: %v", err)
	}
	if res.Applied {
		t.Fatal("request against a blocking target was applied")
	}
	if _, err := m.FriendEdge(ctx, "dev-a", "dev-b"); !errors.Is(err, ErrNotFound) {
		t.Fatal("silent drop wrote a friends edge")
	}
	// The blocker's own request is refused normally (their state IS blocked).
	if _, err := m.ApplyFriendAction(ctx, "dev-b", "dev-a", FriendActRequest); !errors.Is(err, ErrFriendIllegal) {
		t.Fatalf("blocker request err = %v, want illegal", err)
	}
}

// TestApplyFriendAction_UnblockReturnsToStranger: unblock removes the directed
// row and the pair can start a fresh lifecycle.
func TestApplyFriendAction_UnblockReturnsToStranger(t *testing.T) {
	ctx := context.Background()
	m := newFriendMem(t)

	mustApply(t, m, "dev-a", "dev-b", FriendActBlock)
	res := mustApply(t, m, "dev-a", "dev-b", FriendActUnblock)
	if res.State != FriendStranger {
		t.Fatalf("unblock state = %s", res.State)
	}
	if ok, _ := m.IsBlocked(ctx, "dev-a", "dev-b"); ok {
		t.Fatal("blocks row survived unblock")
	}
	// Fresh lifecycle works again.
	mustApply(t, m, "dev-a", "dev-b", FriendActRequest)
	mustApply(t, m, "dev-b", "dev-a", FriendActAccept)
	e, err := m.FriendEdge(ctx, "dev-a", "dev-b")
	if err != nil || e.State != EdgeStateAccepted {
		t.Fatalf("post-unblock lifecycle edge = %+v err=%v", e, err)
	}
}

func TestApplyFriendAction_BadPeer(t *testing.T) {
	ctx := context.Background()
	m := newFriendMem(t)
	for _, c := range [][2]string{{"", "dev-b"}, {"dev-a", ""}, {"dev-a", "dev-a"}} {
		if _, err := m.ApplyFriendAction(ctx, c[0], c[1], FriendActRequest); !errors.Is(err, ErrFriendBadPeer) {
			t.Fatalf("ApplyFriendAction(%q,%q) err = %v, want ErrFriendBadPeer", c[0], c[1], err)
		}
	}
}

// TestApplyFriendAction_ConcurrentSoleApplier hammers the applier from both
// sides under -race: the lock serializes derivation+apply, so the final state
// must be a coherent member of the model (and never a corrupt edge).
func TestApplyFriendAction_ConcurrentSoleApplier(t *testing.T) {
	ctx := context.Background()
	m := newFriendMem(t)

	var wg sync.WaitGroup
	acts := []FriendAction{FriendActRequest, FriendActAccept, FriendActCancel, FriendActDecline, FriendActUnfriend}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			actor, peer := "dev-a", "dev-b"
			if n%2 == 1 {
				actor, peer = peer, actor
			}
			for j := 0; j < 200; j++ {
				_, _ = m.ApplyFriendAction(ctx, actor, peer, acts[(n+j)%len(acts)]) // errors expected; races are not
			}
		}(i)
	}
	wg.Wait()
	assertFriendStatesLegal(t, m)
}

func mustApply(t *testing.T, m *Memory, actor, peer string, a FriendAction) FriendApply {
	t.Helper()
	res, err := m.ApplyFriendAction(context.Background(), actor, peer, a)
	if err != nil || !res.Applied {
		t.Fatalf("%s(%s→%s): res=%+v err=%v", a, actor, peer, res, err)
	}
	return res
}

// assertFriendStatesLegal pins the ADR-T5-4 invariant on the whole table:
// every persisted friends.state ∈ {pending,accepted}.
func assertFriendStatesLegal(t *testing.T, m *Memory) {
	t.Helper()
	m.mu.RLock()
	defer m.mu.RUnlock()
	for k, e := range m.friends {
		if e.State != EdgeStatePending && e.State != EdgeStateAccepted {
			t.Fatalf("friends[%q].state = %q outside {pending,accepted}", k, e.State)
		}
	}
}
