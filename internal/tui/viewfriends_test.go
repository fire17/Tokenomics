package tui

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	teatest "github.com/charmbracelet/x/exp/teatest/v2"

	"tokenomics/internal/core/social"
)

// allFiveStates is one edge in each enumerated FriendState (social.States order),
// for evidence that every state renders a distinct label.
func allFiveStates() []social.FriendView {
	return []social.FriendView{
		{Peer: "stan", State: social.Stranger},
		{Peer: "otto", State: social.PendingOut},
		{Peer: "ida", State: social.PendingIn},
		{Peer: "amy", State: social.Accepted},
		{Peer: "kai", State: social.Blocked},
	}
}

// keyPress builds a KeyPressMsg for the given key string, matching how the
// existing TUI update tests synthesize navigation keys.
func fkey(s string) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
}

func TestSortFriends_PriorityThenPeer(t *testing.T) {
	in := []social.FriendView{
		{Peer: "zed", State: social.Accepted},
		{Peer: "amy", State: social.Accepted},
		{Peer: "bob", State: social.PendingIn},
		{Peer: "kai", State: social.Blocked},
		{Peer: "moe", State: social.PendingOut},
	}
	got := sortFriends(in)
	want := []string{"bob", "amy", "zed", "moe", "kai"} // pending_in, accepted(amy<zed), pending_out, blocked
	for i, w := range want {
		if got[i].Peer != w {
			t.Fatalf("sortFriends order[%d] = %q, want %q (full: %v)", i, got[i].Peer, w, peers(got))
		}
	}
	// sortFriends must not mutate its input slice ordering.
	if in[0].Peer != "zed" {
		t.Fatalf("sortFriends mutated input: in[0]=%q", in[0].Peer)
	}
}

func peers(fs []social.FriendView) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Peer
	}
	return out
}

func TestFriendStateLabel_AllStates(t *testing.T) {
	// Every enumerated FriendState must map to a non-empty, distinct label so no
	// state ever renders blank (the enum golden is social.States).
	seen := map[string]bool{}
	for _, s := range social.States {
		lbl := friendStateLabel(s)
		if lbl == "" {
			t.Fatalf("friendStateLabel(%q) is empty", s)
		}
		if seen[lbl] {
			t.Fatalf("friendStateLabel(%q)=%q is not distinct", s, lbl)
		}
		seen[lbl] = true
	}
}

func TestFriendsView_Empty(t *testing.T) {
	out := newFriendsFrame(nil).friendsView()
	if !strings.Contains(out, "Friends") {
		t.Fatalf("empty view missing title:\n%s", out)
	}
	if !strings.Contains(out, "no friends yet") {
		t.Fatalf("empty view missing honest empty line:\n%s", out)
	}
}

func TestFriendsView_ListsPeersAndStates(t *testing.T) {
	f := newFriendsFrame([]social.FriendView{
		{Peer: "alice", State: social.Accepted},
		{Peer: "carol", State: social.PendingIn},
	})
	out := f.friendsView()
	for _, want := range []string{"alice", "carol", "friend", "wants to be friends", "friend(s)", "incoming request(s)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("friendsView missing %q:\n%s", want, out)
		}
	}
	// pending_in sorts to the top (actionable first): carol's row precedes alice's.
	if strings.Index(out, "carol") > strings.Index(out, "alice") {
		t.Fatalf("expected pending_in (carol) before accepted (alice):\n%s", out)
	}
}

func TestUpdateFriends_CursorClamped(t *testing.T) {
	f := newFriendsFrame([]social.FriendView{
		{Peer: "a", State: social.Accepted},
		{Peer: "b", State: social.Accepted},
	})
	// up at the top is a floor no-op.
	if f.updateFriends(fkey("k")).cursor != 0 {
		t.Fatal("cursor moved above 0")
	}
	f = f.updateFriends(fkey("j"))
	if f.cursor != 1 {
		t.Fatalf("cursor = %d after down, want 1", f.cursor)
	}
	// down at the bottom is a ceiling no-op.
	if f.updateFriends(fkey("j")).cursor != 1 {
		t.Fatal("cursor moved past last row")
	}
}

// FRIENDSM-013: the last-synced staleness marker renders a compact "Nh ago" for a
// stamped sync and an honest "never" before the first read — always a NORMAL dim
// line, never an error (the lastSyncedLine precedent, DESIGN 14).
func TestFriendsView_LastSyncedMarker(t *testing.T) {
	now := time.Now()
	f := newFriendsFrame([]social.FriendView{{Peer: "amy", State: social.Accepted}})
	f.lastSync = now.Add(-2 * time.Hour) // deterministic delta ⇒ "2h ago"
	out := plain(f.friendsView())
	if !strings.Contains(out, "last synced 2h ago") {
		t.Fatalf("populated view missing the 2h-ago staleness marker:\n%s", out)
	}
	for _, bad := range []string{"error", "ERROR", "failed"} {
		if strings.Contains(out, bad) {
			t.Fatalf("a stale sync must never render as an error, found %q:\n%s", bad, out)
		}
	}
	// Never-synced (zero stamp) is also a normal state, on the empty frame too.
	empty := plain(newFriendsFrame(nil).friendsView())
	if !strings.Contains(empty, "last synced: never") {
		t.Fatalf("empty/never-synced view missing the honest 'never' marker:\n%s", empty)
	}
}

// FRIENDSM-013 GOLDEN FRAME (teatest, tui-evidence method 1): drive the real
// bubbletea loop end-to-end — open the friends view via the global 'P' key, prove
// all five FriendStates render distinct labels alongside the last-synced marker,
// then prove a mirror RECONCILE (a fresh authoritative edge read) updates the
// frame live. loadFriends supplies the initial edges; friendsLoadedMsg is the
// reconcile the core-mirror read lands as.
func TestFriendsView_Frame_AllStatesAndReconcile(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "" {
		t.Skip("teatest frame deadline flakes on slow shared CI runners (10s+ on the first live run, 2026-07-07); stays enforced locally + in the pre-push battery")
	}
	m := NewModel(fixtureSnapshot(), true)
	m.loadFriends = func() ([]social.FriendView, error) { return allFiveStates(), nil }

	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(160, 50))

	// 'P' opens the dedicated friends view and seeds the authoritative read.
	tm.Send(key('P'))
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("Friends")) &&
			bytes.Contains(b, []byte("wants to be friends")) && // pending_in
			bytes.Contains(b, []byte("request sent")) && // pending_out
			bytes.Contains(b, []byte("blocked")) && // blocked
			bytes.Contains(b, []byte("stranger")) && // stranger
			bytes.Contains(b, []byte("friend(s)")) && // accepted (count line)
			bytes.Contains(b, []byte("last synced")) // staleness marker
	}, teatest.WithDuration(10*time.Second))

	// Mirror reconcile: a fresh edge read where 'ida' accepted and a brand-new
	// peer 'newbie' sent us a request. The list must reflect it live.
	tm.Send(friendsLoadedMsg{friends: []social.FriendView{
		{Peer: "amy", State: social.Accepted},
		{Peer: "ida", State: social.Accepted},
		{Peer: "newbie", State: social.PendingIn},
	}})
	// Only the changed cells are re-written to the diff stream, so assert on the
	// newly-arrived peer (the last-synced line is unchanged and not re-emitted).
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("newbie"))
	}, teatest.WithDuration(10*time.Second))

	tm.Send(tea.KeyPressMsg{Code: tea.KeyEsc}) // esc returns to the prior view (dashboard)
	tm.Send(key('q'))                          // then quit so the program loop exits
	tm.WaitFinished(t, teatest.WithFinalTimeout(10*time.Second))
}

// FRIENDSM-013 (direct-Update evidence, no interaction-timing flake): the global
// 'P' key opens the dedicated viewFriends state from the dashboard, seeds the
// edge read, and a subsequent reconcile re-sorts + reclamps. Mirrors the
// messages_test apply/plain idiom.
func TestFriends_GlobalPOpensAndReconciles(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 160, 50)
	m.loadFriends = func() ([]social.FriendView, error) { return allFiveStates(), nil }

	m = apply(m, key('P'))
	if m.view != viewFriends {
		t.Fatalf("'P' should open the friends view, got view %v", m.view)
	}
	// apply() drops the Cmd openFriends returns, so simulate the authoritative edge
	// read landing (the messages_test onMsgThreads idiom) to seed the frame.
	m = apply(m, friendsLoadedMsg{friends: allFiveStates()})
	frame := plain(m.View().Content)
	for _, want := range []string{"wants to be friends", "request sent", "blocked", "stranger", "last synced"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("friends frame missing %q:\n%s", want, frame)
		}
	}
	// Reconcile with a smaller, changed set — cursor reclamps, new state shows.
	m = apply(m, friendsLoadedMsg{friends: []social.FriendView{{Peer: "zoe", State: social.PendingIn}}})
	frame = plain(m.View().Content)
	if !strings.Contains(frame, "zoe") {
		t.Fatalf("reconcile should surface the new peer 'zoe':\n%s", frame)
	}
	// esc/P returns to the remembered dashboard view.
	m = apply(m, key('P'))
	if m.view != viewDashboard {
		t.Fatalf("'P' toggle should return to the dashboard, got %v", m.view)
	}
}

func TestSetFriends_ReclampsCursor(t *testing.T) {
	f := newFriendsFrame([]social.FriendView{
		{Peer: "a", State: social.Accepted},
		{Peer: "b", State: social.Accepted},
		{Peer: "c", State: social.Accepted},
	})
	f = f.updateFriends(fkey("j")).updateFriends(fkey("j")) // cursor = 2
	f = f.setFriends([]social.FriendView{{Peer: "a", State: social.Accepted}})
	if f.cursor != 0 {
		t.Fatalf("cursor = %d after shrink, want 0", f.cursor)
	}
	if len(f.friends) != 1 {
		t.Fatalf("friends len = %d, want 1", len(f.friends))
	}
}
