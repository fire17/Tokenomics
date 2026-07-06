package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/social"
)

// View-friends surface (FRIENDSM-013). A self-contained secondary frame that
// lists the acting dev's friend edges with their actor-relative state, matching
// the messaging notification center idiom (viewMessages): a standalone cursor
// list over a slice of pre-read model state, rendered by PURE formatting — every
// read happens off the render path (the SocialCounts/loadThreads precedent,
// VAL-SOC-007). This file owns ONLY the frame: the standalone friendsFrame
// value, its navigation handler, and its view renderer. It intentionally does
// NOT register a viewState, add a Model field, or wire a key — those are the
// single-file integration edits reserved for W-SOC-VIEWFRIENDS (see
// INTEGRATION-VIEWFRIENDS.md). It renders ONLY what the social API exposes
// (FriendView.Peer + FriendView.State, substrate.go): no last-activity, no
// mutual-count, nothing the authoritative edge read does not carry.

// friendsFrame is the standalone state the view-friends surface needs: the
// authoritative friend-edge read (projected to the local FriendView), plus a
// cursor. It is a value type reconciled the same way as the messaging thread
// list — a fresh []social.FriendView is read OFF the render path (a
// loadFriends closure in the DI layer) and applied on the update path; View
// only formats it. Kept standalone (not embedded in Model yet) so the wiring
// worker can graft the two fields verbatim.
type friendsFrame struct {
	friends []social.FriendView
	cursor  int
	// lastSync is when the authoritative edge read that produced `friends` was
	// applied (stamped on the update path by onFriendsLoaded, the msgLastSync
	// idiom). Zero ⇒ never synced. It backs the "last synced Nh ago" staleness
	// marker — a stale or never-synced mirror is a NORMAL offline state, never an
	// error (the lastSyncedLine precedent, DESIGN 14 / VAL-FRIENDSM-013).
	lastSync time.Time
}

// newFriendsFrame builds a frame over a friend-edge read, sorted into the
// display order (friendsView never sorts — sorting is an update-path concern,
// like sortThreadsByUpdated).
func newFriendsFrame(friends []social.FriendView) friendsFrame {
	return friendsFrame{friends: sortFriends(friends), cursor: 0}
}

// setFriends applies a fresh friend-edge read, re-sorted and cursor-clamped —
// the onMsgThreads reconcile idiom (VAL-NOTIFY-009). A shrunk list never leaves
// the cursor dangling past the end.
func (f friendsFrame) setFriends(friends []social.FriendView) friendsFrame {
	f.friends = sortFriends(friends)
	if f.cursor >= len(f.friends) {
		f.cursor = 0
	}
	return f
}

// updateFriends handles navigation inside the frame: up/k and down/j move the
// cursor, clamped to the list bounds. It mirrors updateMessages' key handling
// but touches ONLY frame-local state (no view transition, no quit) so the
// wiring worker can decide how esc/q compose with the global model. Non-nav
// keys are a no-op — the caller routes them.
func (f friendsFrame) updateFriends(key tea.KeyPressMsg) friendsFrame {
	switch key.String() {
	case "up", "k":
		if f.cursor > 0 {
			f.cursor--
		}
	case "down", "j":
		if f.cursor < len(f.friends)-1 {
			f.cursor++
		}
	}
	return f
}

// friendStatePriority orders the states for display: an incoming request
// (pending_in) is the most actionable, then established friends, then our own
// outbound pending, then blocked, then bare strangers (rarely persisted). The
// numeric rank is the sort key; ties break on peer id.
func friendStatePriority(s social.FriendState) int {
	switch s {
	case social.PendingIn:
		return 0
	case social.Accepted:
		return 1
	case social.PendingOut:
		return 2
	case social.Blocked:
		return 3
	case social.Stranger:
		return 4
	default:
		return 5
	}
}

// sortFriends returns the friends in display order: by state priority
// (actionable first), then peer id ascending. Stable so equal keys render
// deterministically for seeded fixtures (the sortThreadsByUpdated precedent).
func sortFriends(in []social.FriendView) []social.FriendView {
	out := make([]social.FriendView, len(in))
	copy(out, in)
	sort.SliceStable(out, func(i, j int) bool {
		pi, pj := friendStatePriority(out[i].State), friendStatePriority(out[j].State)
		if pi != pj {
			return pi < pj
		}
		return out[i].Peer < out[j].Peer
	})
	return out
}

// friendStateDot returns the pre-styled status glyph for a friend state,
// reusing the checkbox dot palette (dotGreenStyle ● active, dotWhiteStyle ●
// available, dotDimStyle ○ inactive — style.go). Accepted is a live green edge;
// a pending edge (either direction) is a white "in flight" dot; blocked and
// stranger are dim.
func friendStateDot(s social.FriendState) string {
	switch s {
	case social.Accepted:
		return dotGreenStyle.Render("●")
	case social.PendingIn, social.PendingOut:
		return dotWhiteStyle.Render("●")
	default:
		return dotDimStyle.Render("○")
	}
}

// friendStateLabel returns the human-facing, actor-relative label for a friend
// state. The wording keeps the block DIRECTION unleaked (a peer who blocked us
// reads as "stranger" upstream in LocalState, VAL-FRIENDSM-001): "blocked" here
// means WE blocked the peer.
func friendStateLabel(s social.FriendState) string {
	switch s {
	case social.Accepted:
		return "friend"
	case social.PendingIn:
		return "wants to be friends"
	case social.PendingOut:
		return "request sent"
	case social.Blocked:
		return "blocked"
	case social.Stranger:
		return "stranger"
	default:
		return string(s)
	}
}

// friendStateStyled renders the label in the palette matching its dot: an
// incoming request is warn-highlighted (it wants action), an accepted edge is
// ok-green, everything else is dim.
func friendStateStyled(s social.FriendState) string {
	switch s {
	case social.Accepted:
		return okStyle.Render(friendStateLabel(s))
	case social.PendingIn:
		return warnStyle.Render(friendStateLabel(s))
	default:
		return dimStyle.Render(friendStateLabel(s))
	}
}

// friendsCountLine summarizes the list: N friend(s), and the actionable pending
// splits when present — derived by a single pass, not a stored field (the
// socialSummaryLine precedent). Returns a dim summary; the pending pieces are
// omitted when zero so a settled list reads clean.
func (f friendsFrame) friendsCountLine() string {
	var accepted, pendIn, pendOut, blocked int
	for _, fr := range f.friends {
		switch fr.State {
		case social.Accepted:
			accepted++
		case social.PendingIn:
			pendIn++
		case social.PendingOut:
			pendOut++
		case social.Blocked:
			blocked++
		}
	}
	parts := []string{fmt.Sprintf("%d friend(s)", accepted)}
	if pendIn > 0 {
		parts = append(parts, fmt.Sprintf("%d incoming request(s)", pendIn))
	}
	if pendOut > 0 {
		parts = append(parts, fmt.Sprintf("%d request(s) sent", pendOut))
	}
	if blocked > 0 {
		parts = append(parts, fmt.Sprintf("%d blocked", blocked))
	}
	return dimStyle.Render(strings.Join(parts, " · "))
}

// friendsSyncedLine renders the "last synced Nh ago" staleness marker of the
// friends list (VAL-FRIENDSM-013). It reuses the messaging relAge formatter and
// is ALWAYS a plain dim line: a stale or never-synced local mirror is an expected
// offline state — the authoritative edge read simply has not run yet — never an
// error (the lastSyncedLine precedent, DESIGN 14).
func (f friendsFrame) friendsSyncedLine() string {
	if f.lastSync.IsZero() {
		return dimStyle.Render("last synced: never — friends sync when a transport is connected")
	}
	return dimStyle.Render("last synced " + relAge(f.lastSync, time.Now()))
}

// friendsView renders the view-friends frame: a title, the friend rows (cursor,
// status dot, peer id, state label) in display order, a derived summary line, the
// last-synced staleness marker, and a key hint. Pure formatting of pre-seeded
// state — no I/O, no economics, the messagesView contract. An empty edge set
// renders an honest empty line, never a blank or broken frame.
func (f friendsFrame) friendsView() string {
	var lines []string
	title := panelTitleStyle.Render("Friends")
	if len(f.friends) == 0 {
		title += dimStyle.Render("  — none yet")
	}
	lines = append(lines, title, "")

	if len(f.friends) == 0 {
		lines = append(lines,
			dimStyle.Render("no friends yet — send a friend request to a peer to get started"),
			"",
			f.friendsSyncedLine(),
			"",
			dimStyle.Render("esc back"))
		return strings.Join(lines, "\n")
	}

	for i, fr := range f.friends {
		cursor := "  "
		if i == f.cursor {
			cursor = accentStyle.Render("> ")
		}
		peer := fr.Peer
		if peer == "" {
			peer = dimStyle.Render("(unknown peer)")
		} else {
			peer = valueStyle.Render(peer)
		}
		row := cursor + friendStateDot(fr.State) + " " + peer +
			dimStyle.Render("  · ") + friendStateStyled(fr.State)
		lines = append(lines, row)
	}

	lines = append(lines, "", f.friendsCountLine())
	lines = append(lines, "", f.friendsSyncedLine())
	lines = append(lines, "", dimStyle.Render("up/down move · r refresh · esc back"))
	return strings.Join(lines, "\n")
}

// ---- Model integration (FRIENDSM-013 wiring, W-SOC-VIEWFRIENDS) ----
//
// The friends surface follows the messaging notification-center idiom exactly:
// the authoritative edge read happens OFF the render path in a tea.Cmd goroutine
// (loadFriendsCmd), lands as a typed message (friendsLoadedMsg), and is applied
// on the update path (onFriendsLoaded) — View() only ever formats pre-seeded
// state (VAL-SOC-007 / VAL-NOTIFY-012). The reconcile itself lives in
// internal/core/social (Substrate.Friends → the local mirror); the TUI only
// consumes the projected []social.FriendView.

// friendsLoadedMsg carries a fresh authoritative friend-edge read back onto the
// update loop. err is deliberately NOT an error state on this surface: an
// unreadable/absent mirror renders as an honest empty list with a stale
// last-synced line (DESIGN 14), never a broken frame.
type friendsLoadedMsg struct {
	friends []social.FriendView
	err     error
}

// loadFriendsCmd reads the authoritative friend edges (the local mirror, via the
// injected loadFriends closure) in a command goroutine — off the render path,
// like loadThreadsCmd. nil-closure safe: an unwired surface stays inert.
func (m Model) loadFriendsCmd() tea.Cmd {
	load := m.loadFriends
	if load == nil {
		return nil
	}
	return func() tea.Msg {
		fs, err := load()
		return friendsLoadedMsg{friends: fs, err: err}
	}
}

// onFriendsLoaded applies a fresh edge read (the onMsgThreads reconcile idiom):
// re-sort + cursor-clamp via setFriends, then stamp the sync instant so the
// "last synced Nh ago" marker advances. A read error leaves the prior list and
// stamp untouched — the line simply stays stale (a normal offline state).
func (m Model) onFriendsLoaded(v friendsLoadedMsg) (Model, tea.Cmd) {
	if v.err == nil {
		m.friends = m.friends.setFriends(v.friends)
		m.friends.lastSync = time.Now()
	}
	return m, nil
}

// openFriends opens (or toggles closed) the dedicated friends list. It follows
// the openMessages/Settings prevView idiom: remember the current view for
// esc-return, clear once (geometry differs), and seed a fresh edge read off the
// render path.
func (m Model) openFriends() (tea.Model, tea.Cmd) {
	if m.view == viewFriends {
		m.view = m.friendsPrevView
		return m, tea.ClearScreen
	}
	m.friendsPrevView = m.view
	m.view = viewFriends
	cmds := []tea.Cmd{tea.ClearScreen}
	if c := m.loadFriendsCmd(); c != nil {
		cmds = append(cmds, c)
	}
	return m, tea.Batch(cmds...)
}

// updateFriendsView routes keys while the friends list is open: q/ctrl+c quit,
// esc/b return to the remembered view, r re-reads the mirror, and up/down/j/k
// delegate to the frame-local cursor handler (updateFriends). It mirrors
// updateMessages so esc/quit compose with the global model consistently.
func (m Model) updateFriendsView(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "q", "ctrl+c":
		m.quitting = true
		return m, tea.Quit
	case "esc", "b":
		m.view = m.friendsPrevView
		return m, tea.ClearScreen
	case "r":
		return m, m.loadFriendsCmd()
	}
	m.friends = m.friends.updateFriends(key)
	return m, nil
}
