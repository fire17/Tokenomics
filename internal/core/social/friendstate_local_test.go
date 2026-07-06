package social

import (
	"strings"
	"testing"

	"tokenomics/internal/core/msg"
)

// TestFriendState_ExactSet asserts the local-view enum is EXACTLY the five
// declared values with no blocked_in / declined leak (VAL-FRIENDSM-001).
func TestFriendState_ExactSet(t *testing.T) {
	want := map[FriendState]bool{Stranger: true, PendingOut: true, PendingIn: true, Accepted: true, Blocked: true}
	if len(States) != len(want) {
		t.Fatalf("want %d states, got %d: %v", len(want), len(States), States)
	}
	got := map[FriendState]bool{}
	for _, s := range States {
		if s == "blocked_in" || s == "declined" {
			t.Fatalf("forbidden local-view value present (block direction / terminal decline must never leak): %q", s)
		}
		if !want[s] {
			t.Fatalf("unexpected state %q not in the pinned 5-value set", s)
		}
		got[s] = true
	}
	for s := range want {
		if !got[s] {
			t.Fatalf("missing required state %q", s)
		}
	}
}

// TestFriendAction_ExactSet asserts the action vocabulary is EXACTLY the seven
// lifecycle verbs social owns — no more, no fewer (VAL-FRIENDSM-002).
func TestFriendAction_ExactSet(t *testing.T) {
	want := map[FriendAction]bool{
		ActRequest: true, ActAccept: true, ActDecline: true, ActCancel: true,
		ActUnfriend: true, ActBlock: true, ActUnblock: true,
	}
	if len(Actions) != len(want) {
		t.Fatalf("want %d actions, got %d: %v", len(want), len(Actions), Actions)
	}
	for _, a := range Actions {
		if !want[a] {
			t.Fatalf("unexpected action %q not in the pinned 7-verb set", a)
		}
	}
}

// TestTransitionIllegal_ErrorNamesAction asserts every illegal cell returns an
// explicit error that NAMES the rejected action, leaving the state unchanged and
// never a zero-value state (VAL-FRIENDSM-004, P13 explicit errors).
func TestTransitionIllegal_ErrorNamesAction(t *testing.T) {
	// A representative sample of illegal cells named by the contract.
	illegal := []struct {
		cur FriendState
		act FriendAction
	}{
		{Stranger, ActAccept},
		{Stranger, ActCancel},
		{Stranger, ActUnfriend},
		{Stranger, ActUnblock},
		{PendingOut, ActAccept},
		{PendingIn, ActCancel},
		{Accepted, ActAccept},
	}
	for _, c := range illegal {
		next, err := Transition(c.cur, c.act)
		if err == nil {
			t.Fatalf("(%s,%s) must be illegal, got nil error -> %s", c.cur, c.act, next)
		}
		if next != c.cur {
			t.Fatalf("(%s,%s) illegal must return INPUT state unchanged, got %q", c.cur, c.act, next)
		}
		if next == "" {
			t.Fatalf("(%s,%s) must never return a zero-value state", c.cur, c.act)
		}
		if !strings.Contains(err.Error(), string(c.act)) {
			t.Fatalf("(%s,%s) error must name the rejected action %q, got %q", c.cur, c.act, c.act, err.Error())
		}
	}
	// An unknown verb is a distinct, explicit error kind (also names the verb).
	if _, err := Transition(Stranger, FriendAction("teleport")); err == nil || !strings.Contains(err.Error(), "teleport") {
		t.Fatalf("unknown action must error and name the verb, got %v", err)
	}
}

// TestSetFriend_NoLocalAuthoritativeWrite asserts SetFriend emits exactly one
// friend-msg and does NOT self-mutate the authoritative edge: the Friends() read
// is byte-identical before and after, since spine is the sole applier and the
// local mirror only reconciles from a server sync round-trip (VAL-FRIENDSM-008).
func TestSetFriend_NoLocalAuthoritativeWrite(t *testing.T) {
	f := &fakeSub{friends: []FriendView{{Peer: "dev_b", State: Stranger}}}
	s := New(f, "dev_a")

	before, _ := s.Sub.Friends()
	if err := s.SetFriend("dev_b", ActRequest); err != nil {
		t.Fatal(err)
	}
	after, _ := s.Sub.Friends()

	if len(f.sends) != 1 || f.sends[0].Kind != KindFriendMsg {
		t.Fatalf("want exactly one friend-msg send, got %+v", f.sends)
	}
	if len(before) != len(after) {
		t.Fatalf("authoritative edge count changed locally: before %d after %d", len(before), len(after))
	}
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("SetFriend mutated the local authoritative edge %+v -> %+v (spine is sole applier)", before[i], after[i])
		}
	}
	// The mirrored state stays Stranger until a server sync round-trip flips it.
	if st, _ := s.LocalState("dev_b"); st != Stranger {
		t.Fatalf("local view must stay %q pre-sync (no optimistic authoritative write), got %q", Stranger, st)
	}
}

// TestBlock_LocalViewRoundTrip asserts a directed block then unblock yields a
// local-view stranger (never accepted), and neither call mutates the mutual
// friend-edge read — the blocks row is a separate directed relation
// (VAL-FRIENDSM-009).
func TestBlock_LocalViewRoundTrip(t *testing.T) {
	f := &fakeSub{} // no authoritative edge => local view falls back to the block mirror
	s := New(f, "dev_a")

	if st, _ := s.LocalState("dev_b"); st != Stranger {
		t.Fatalf("pre-block view = %q, want stranger", st)
	}
	s.Blocks.Block("dev_b")
	if st, _ := s.LocalState("dev_b"); st != Blocked {
		t.Fatalf("post-block view = %q, want blocked", st)
	}
	s.Blocks.Unblock("dev_b")
	if st, _ := s.LocalState("dev_b"); st != Stranger {
		t.Fatalf("post-unblock view = %q, want stranger (unblock must NEVER restore accepted)", st)
	}

	// The mutual edge is a separate relation: blocking never fabricates or drops
	// an authoritative friend edge in the mirror.
	f.friends = []FriendView{{Peer: "dev_c", State: Accepted}}
	s.Blocks.Block("dev_c")
	if st, _ := s.LocalState("dev_c"); st != Accepted {
		t.Fatalf("authoritative accepted edge must be unchanged by a local block, got %q", st)
	}
	got, _ := s.Sub.Friends()
	if len(got) != 1 || got[0].State != Accepted {
		t.Fatalf("block must not mutate the mutual edge set, got %+v", got)
	}
}

// TestFilterInbox_DropsBlockedFrom asserts the local read-time block filter drops
// inbound whose From is blocked and keeps everything else, enforcing the block
// OFFLINE without the server (VAL-FRIENDSM-010, P14).
func TestFilterInbox_DropsBlockedFrom(t *testing.T) {
	bl := NewBlockList()
	bl.Block("dev_troll")
	in := []msg.Message{
		{From: "dev_troll", Kind: "chat"},
		{From: "dev_friend", Kind: "chat"},
		{From: "dev_troll", Kind: "share"},
		{From: "dev_other", Kind: "friend-msg"},
	}
	out := bl.FilterInbox(in)
	if len(out) != 2 {
		t.Fatalf("want 2 non-blocked messages after filter, got %d: %+v", len(out), out)
	}
	for _, m := range out {
		if m.From == "dev_troll" {
			t.Fatalf("blocked peer %q leaked past the read-time filter", m.From)
		}
	}
	// The filter is pure: the input slice is not mutated.
	if len(in) != 4 {
		t.Fatalf("FilterInbox must not mutate its input, len now %d", len(in))
	}
}

// TestBlockFilter_Predicate asserts the BlockFilter predicate T5 hands to T4's
// filter-at-ingest hook reports true exactly for a blocked From — the wiring that
// keeps a blocked peer's inbound stored (log+ack) but off the Badge counter
// (VAL-FRIENDSM-011; the T4 badge side is proven in internal/core/msg).
func TestBlockFilter_Predicate(t *testing.T) {
	bl := NewBlockList()
	bl.Block("dev_troll")
	if !bl.BlockFilter(msg.Message{From: "dev_troll"}) {
		t.Fatal("BlockFilter must report true for a blocked From (so it is filtered off the Badge)")
	}
	if bl.BlockFilter(msg.Message{From: "dev_friend"}) {
		t.Fatal("BlockFilter must report false for a non-blocked From")
	}
}

// TestMirror_ReconcileOverwritesFromAuthority asserts the local mirror is NEVER
// the authority: a fresh sync REPLACES the block mirror wholesale from the
// server's authoritative set, and the local view follows the authoritative edge
// read (offline complement that reconciles on sync — VAL-FRIENDSM-013/014).
func TestMirror_ReconcileOverwritesFromAuthority(t *testing.T) {
	f := &fakeSub{friends: []FriendView{{Peer: "dev_b", State: Accepted}}}
	s := New(f, "dev_a")
	s.Blocks.Reconcile([]string{"dev_x", "dev_y"})

	if !s.Blocks.IsBlocked("dev_x") || !s.Blocks.IsBlocked("dev_y") {
		t.Fatal("reconcile must seed the mirror from the authoritative block set")
	}

	// Next sync: server purged dev_x's relations (offboarding) and dev_b unfriended.
	// The authoritative read shrinks and the reconcile drops the purged block.
	f.friends = nil
	s.Blocks.Reconcile([]string{"dev_y"})
	if s.Blocks.IsBlocked("dev_x") {
		t.Fatal("offboarding reconcile must drop dev_x's purged block row from the mirror")
	}
	if !s.Blocks.IsBlocked("dev_y") {
		t.Fatal("a still-live block must survive reconcile")
	}
	if st, _ := s.LocalState("dev_b"); st != Stranger {
		t.Fatalf("mirror must reflect the shrunken authoritative edge read after sync, got %q for the unfriended peer", st)
	}
}
