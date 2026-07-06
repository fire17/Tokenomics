package tui

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/social"
)

// Messaging notification surface (W-MSG-NOTIFY, DESIGN 7 / ADR-M2/M6/M8).
//
// The model NEVER computes unread itself: the store owns it (O(1) cached
// counters) and every read happens in a tea.Cmd goroutine off the render path,
// seeded through the injected closures (loadBadge/loadThreads/markRead/
// syncInbox — the AuthorSave nil-closure idiom). View() only formats state that
// is already on the model (VAL-NOTIFY-007/012). The chat/compose surface is
// W-MSG-CHAT's; this file owns the badge, the notification center (viewMessages),
// the minimal thread view shell, toasts, and the single-flighted refresh.

// msgBadgeMsg carries a fresh Badge read back onto the update loop.
type msgBadgeMsg struct {
	badge msg.Badge
	err   error
}

// msgThreadsMsg carries the thread list (+ the badge read that came with it).
type msgThreadsMsg struct {
	threads []msg.ThreadMeta
	badge   msg.Badge
	err     error
}

// msgSyncDoneMsg reports a finished inbox refresh (transport pull + ingest +
// re-read). err is deliberately NOT surfaced as an error state: an unreachable
// server renders as a stale-but-normal "last synced Nh ago" line (DESIGN 14).
type msgSyncDoneMsg struct {
	threads []msg.ThreadMeta
	badge   msg.Badge
	err     error
}

// msgThreadMsgsMsg carries one thread's messages for the minimal thread view.
type msgThreadMsgsMsg struct {
	id   string
	msgs []msg.Message
	err  error
}

// msgSocialMsg carries a fresh SocialSummary read back onto the update loop
// (VAL-SOC-007) — computed in a command goroutine, never on the render path.
type msgSocialMsg struct {
	summary social.SocialSummary
}

// msgSentMsg signals a completed send — raised by the compose/send surface
// (W-MSG-CHAT) and by tests; shows the transient "message sent" toast
// (VAL-NOTIFY-010).
type msgSentMsg struct{}

// composeOwnsInput reports whether a compose-style form currently owns the
// keyboard (the model.go short-circuit routes every key to it first). While it
// does, an inbound message is suppressed to a silent badge increment — no
// toast, no redraw of the compose buffer (VAL-NOTIFY-008).
func (m Model) composeOwnsInput() bool {
	return (m.view == viewAuthoring && m.authoring != nil) || m.msgCompose != nil
}

// setMsgBadge installs a fresh badge and PRE-RENDERS the status fragment so the
// View() hot path appends a ready string (allocation-free badge overhead,
// VAL-NOTIFY-007). An increased total raises the "new reply" toast — unless a
// compose form owns input, in which case the arrival stays a silent badge
// increment (VAL-NOTIFY-008).
func (m *Model) setMsgBadge(b msg.Badge) {
	grew := b.Total > m.msgBadge.Total
	m.msgBadge = b
	if b.Total > 0 {
		m.msgBadgeStr = dimStyle.Render("✉ ") + okStyle.Render(fmt.Sprintf("● %d", b.Total))
	} else {
		m.msgBadgeStr = ""
	}
	if grew && !m.composeOwnsInput() {
		m.msgToast = okStyle.Render("✉ new reply — press M to read")
	}
}

// loadBadgeCmd reads the badge from the store in a command goroutine (off the
// render path). nil-closure safe.
func (m Model) loadBadgeCmd() tea.Cmd {
	load := m.loadBadge
	if load == nil {
		return nil
	}
	return func() tea.Msg {
		b, err := load()
		return msgBadgeMsg{badge: b, err: err}
	}
}

// loadThreadsCmd reads the thread list (and the badge alongside, one seeding
// message) off the render path.
func (m Model) loadThreadsCmd() tea.Cmd {
	loadT, loadB := m.loadThreads, m.loadBadge
	if loadT == nil {
		return nil
	}
	return func() tea.Msg {
		ts, err := loadT()
		var b msg.Badge
		if loadB != nil {
			if bb, berr := loadB(); berr == nil {
				b = bb
			}
		}
		return msgThreadsMsg{threads: ts, badge: b, err: err}
	}
}

// loadThreadCmd reads one thread's messages for the minimal thread view.
func (m Model) loadThreadCmd(id string) tea.Cmd {
	load := m.loadThread
	if load == nil {
		return nil
	}
	return func() tea.Msg {
		ms, err := load(id, 0)
		return msgThreadMsgsMsg{id: id, msgs: ms, err: err}
	}
}

// socialCountsCmd reads the derived social badge split (incoming shares, unread
// chat, pending friend requests) in a command goroutine — off the render path,
// like every messaging read (VAL-SOC-007). nil-closure safe.
func (m Model) socialCountsCmd() tea.Cmd {
	count := m.socialCounts
	if count == nil {
		return nil
	}
	return func() tea.Msg {
		return msgSocialMsg{summary: count()}
	}
}

// onMsgSocial caches a fresh SocialSummary read (applied on the update path).
func (m Model) onMsgSocial(v msgSocialMsg) (Model, tea.Cmd) {
	m.socialSummary = v.summary
	return m, nil
}

// markReadCmd advances the store's read cursor for the thread and re-reads the
// authoritative badge — all off the render path (VAL-NOTIFY-013).
func (m Model) markReadCmd(id string, upto int64) tea.Cmd {
	mark, load := m.markRead, m.loadBadge
	if mark == nil {
		return nil
	}
	return func() tea.Msg {
		err := mark(id, upto)
		var b msg.Badge
		if load != nil {
			if bb, berr := load(); berr == nil {
				b = bb
			}
		}
		return msgBadgeMsg{badge: b, err: err}
	}
}

// msgRefreshCmd builds the single-flighted inbox refresh command: transport
// pull + ingest (syncInbox, when wired) then a fresh threads+badge read. It
// returns nil while a refresh is already in flight — the reloading-guard idiom
// (VAL-NOTIFY-015) — and nil when messaging is not wired at all. The CALLER
// flips msgSyncing/msgLastSync when it schedules the returned command (value-
// receiver semantics, same contract as onTick's reloading flag).
func (m Model) msgRefreshCmd() tea.Cmd {
	if m.msgSyncing {
		return nil // single-flight: a refresh is already in flight
	}
	syncFn, loadT, loadB := m.syncInbox, m.loadThreads, m.loadBadge
	if syncFn == nil && loadT == nil && loadB == nil {
		return nil // messaging not wired (inert surface)
	}
	return func() tea.Msg {
		var err error
		if syncFn != nil {
			err = syncFn() // slow/blocked transport runs HERE, in the cmd goroutine — View never waits on it (VAL-NOTIFY-012)
		}
		var ts []msg.ThreadMeta
		if loadT != nil {
			if t2, terr := loadT(); terr == nil {
				ts = t2
			}
		}
		var b msg.Badge
		if loadB != nil {
			if bb, berr := loadB(); berr == nil {
				b = bb
			}
		}
		return msgSyncDoneMsg{threads: ts, badge: b, err: err}
	}
}

// scheduleMsgRefresh flips the in-flight guard and returns the refresh command
// (nil when suppressed). Callers: openMessages, the 'r' key, the watch tick.
func (m *Model) scheduleMsgRefresh() tea.Cmd {
	c := m.msgRefreshCmd()
	if c == nil {
		return nil
	}
	m.msgSyncing = true
	m.msgLastSync = time.Now()
	return c
}

// openMessages opens (or toggles closed) the notification center on the global
// 'M' key (ADR-M8), following the Settings prevView idiom. Opening seeds the
// thread list and kicks a refresh — both off the render path.
func (m Model) openMessages() (tea.Model, tea.Cmd) {
	if m.view == viewMessages {
		m.view = m.msgPrevView
		return m, tea.ClearScreen
	}
	if m.view != viewThread {
		m.msgPrevView = m.view
	}
	m.view = viewMessages
	if m.msgCursor >= len(m.msgThreads) {
		m.msgCursor = 0
	}
	// Seed the consent-revoked state so the honest "messaging disabled" line
	// renders without needing a compose attempt first (CHAT-020). One O(1)
	// index-field read on the update path (the authoring-save precedent).
	if m.chatConsent != nil {
		granted, set := m.chatConsent()
		m.msgDisabled = set && !granted
	}
	cmds := []tea.Cmd{tea.ClearScreen}
	if c := m.loadThreadsCmd(); c != nil {
		cmds = append(cmds, c)
	}
	if c := m.socialCountsCmd(); c != nil {
		cmds = append(cmds, c)
	}
	if c := m.scheduleMsgRefresh(); c != nil {
		cmds = append(cmds, c)
	}
	return m, tea.Batch(cmds...)
}

// updateMessages handles keys inside the notification center.
func (m Model) updateMessages(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "q", "ctrl+c":
		m.quitting = true
		return m, tea.Quit
	case "esc", "b":
		m.view = m.msgPrevView
		return m, tea.ClearScreen
	case "up", "k":
		if m.msgCursor > 0 {
			m.msgCursor--
		}
		return m, nil
	case "down", "j":
		if m.msgCursor < len(m.msgThreads)-1 {
			m.msgCursor++
		}
		return m, nil
	case "r":
		// Manual refresh — same single-flight guard as the watch tick
		// (VAL-NOTIFY-015): a second 'r' while one is in flight is a no-op.
		return m, m.scheduleMsgRefresh()
	case "n":
		// New message to the org admin (W-MSG-CHAT): compose kind:chat into the
		// DI-computed "admin:<dev>" thread. Runs the consent lifecycle first
		// (opt-in prompt on first use, disabled state after revoke).
		return m.startMsgCompose("chat", m.selfThreadID())
	case "F":
		// Send feedback to the org admin (rating + experience, W-MSG-CHAT).
		return m.startMsgCompose("feedback", m.selfThreadID())
	case "enter", "right", "l":
		if m.msgCursor < 0 || m.msgCursor >= len(m.msgThreads) {
			return m, nil
		}
		t := m.msgThreads[m.msgCursor]
		m.view = viewThread
		m.msgThreadID = t.ID
		m.msgThreadMsgs = nil
		// Entering a thread reads it: MarkRead(id, LastSeq) clears its unread
		// (VAL-NOTIFY-013). Echo the clear locally for an instant frame; the
		// authoritative badge re-read follows from markReadCmd.
		b := m.msgBadge
		if b.PerThread != nil && b.PerThread[t.ID] > 0 {
			pt := make(map[string]int, len(b.PerThread))
			for k, v := range b.PerThread {
				if k != t.ID {
					pt[k] = v
				}
			}
			b.Total -= b.PerThread[t.ID]
			if b.Total < 0 {
				b.Total = 0
			}
			b.PerThread = pt
			m.setMsgBadge(b)
		}
		if m.msgThreads[m.msgCursor].Unread != 0 {
			m.msgThreads[m.msgCursor].Unread = 0
		}
		return m, tea.Batch(m.markReadCmd(t.ID, t.LastSeq), m.loadThreadCmd(t.ID), tea.ClearScreen)
	}
	return m, nil
}

// updateThread handles keys inside the thread view: esc/b returns to the
// center; c composes a chat reply into THIS thread; F sends feedback to the
// admin thread (W-MSG-CHAT).
func (m Model) updateThread(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "q", "ctrl+c":
		m.quitting = true
		return m, tea.Quit
	case "esc", "b":
		m.view = viewMessages
		return m, tea.Batch(m.loadThreadsCmd(), tea.ClearScreen)
	case "c", "n":
		// Compose a reply into the open thread (chat works on admin AND peer
		// threads — the thread id decides the route, CHAT-005).
		return m.startMsgCompose("chat", m.msgThreadID)
	case "F":
		// Feedback always addresses the dev's own admin thread.
		return m.startMsgCompose("feedback", m.selfThreadID())
	case "I":
		// GAP-002 / #40: open the interactive import picker for the most recent
		// rec-share in this thread. Reuses the headless `msg import` machinery via
		// the injected importFromShare seam; a no-op when unwired (tests) or when the
		// thread carries no importable share.
		return m.openImportFromThread()
	}
	return m, nil
}

// selfThreadID returns the DI-computed "admin:<dev>" thread id ("" when no
// identity is wired — the compose surface stays inert then).
func (m Model) selfThreadID() string {
	if m.selfThread == nil {
		return ""
	}
	return m.selfThread()
}

// onMsgBadge applies a badge read (seed, mark-read result).
func (m Model) onMsgBadge(v msgBadgeMsg) (Model, tea.Cmd) {
	if v.err == nil || v.badge.PerThread != nil || v.badge.Total > 0 {
		m.setMsgBadge(v.badge)
	}
	return m, nil
}

// onMsgThreads applies a thread-list read, kept UpdatedAt-descending
// (VAL-NOTIFY-009). Sorting happens here — on the update path, off render.
func (m Model) onMsgThreads(v msgThreadsMsg) (Model, tea.Cmd) {
	if v.err == nil {
		m.msgThreads = sortThreadsByUpdated(v.threads)
		if m.msgCursor >= len(m.msgThreads) {
			m.msgCursor = 0
		}
		m.setMsgBadge(v.badge)
	}
	return m, nil
}

// onMsgSyncDone finishes a refresh: drop the single-flight guard and apply the
// fresh reads. A transport error is NOT an error state on this surface — the
// last-synced line simply stays stale (rendered as a NORMAL line, DESIGN 14).
func (m Model) onMsgSyncDone(v msgSyncDoneMsg) (Model, tea.Cmd) {
	m.msgSyncing = false
	if v.threads != nil {
		m.msgThreads = sortThreadsByUpdated(v.threads)
		if m.msgCursor >= len(m.msgThreads) {
			m.msgCursor = 0
		}
	}
	if v.badge.PerThread != nil || v.badge.Total > 0 || v.err == nil {
		m.setMsgBadge(v.badge)
	}
	// Resident-mode delivery (DESIGN 6 receive/notify): a completed sync while
	// a thread is open re-reads it so an admin/peer reply becomes visible
	// without leaving the view (send→visible rides the next frame).
	if m.view == viewThread && m.msgThreadID != "" {
		return m, tea.Batch(m.loadThreadCmd(m.msgThreadID), m.socialCountsCmd())
	}
	return m, m.socialCountsCmd()
}

// onMsgThreadMsgs seeds the minimal thread view's messages, ORDERED BY SERVER
// SEQ (never wall-clock At) so display is clock-skew safe (VAL-SOC-004, P15).
func (m Model) onMsgThreadMsgs(v msgThreadMsgsMsg) (Model, tea.Cmd) {
	if v.id == m.msgThreadID && v.err == nil {
		m.msgThreadMsgs = sortMsgsBySeq(v.msgs)
	}
	return m, nil
}

// sortMsgsBySeq returns the messages ordered by server Seq ascending — NEVER by
// wall-clock At (VAL-SOC-004): a monotonic Seq renders in send order regardless
// of At skew. Unsent local echoes (Seq==0, awaiting server ack) sort AFTER every
// acked message (they are the newest, just-composed), stable within that group.
func sortMsgsBySeq(in []msg.Message) []msg.Message {
	out := make([]msg.Message, len(in))
	copy(out, in)
	sort.SliceStable(out, func(i, j int) bool {
		si, sj := out[i].Seq, out[j].Seq
		switch {
		case si == 0 && sj == 0:
			return false // both unsent: keep insertion order
		case si == 0:
			return false // i unsent ⇒ i sorts after acked j
		case sj == 0:
			return true // j unsent ⇒ i (acked) sorts before j
		default:
			return si < sj
		}
	})
	return out
}

// onMsgSent shows the transient "message sent" toast (VAL-NOTIFY-010) — unless
// a compose form owns input (it never steals the buffer, VAL-NOTIFY-008).
func (m Model) onMsgSent() (Model, tea.Cmd) {
	if !m.composeOwnsInput() {
		m.msgToast = okStyle.Render("✓ message sent")
	}
	return m, nil
}

// socialSummaryLine renders the T5 badge split (pending friend requests,
// incoming shares, unread chat) from the injected SocialCounts closure
// (VAL-SOC-007). It returns "" when the closure is unwired or every count is
// zero — social is a purely additive overlay on the messaging center, never a
// snapshot field.
func (m Model) socialSummaryLine() string {
	s := m.socialSummary // cached; refreshed off-render by socialCountsCmd
	if s.FriendPending == 0 && s.IncomingShares == 0 && s.UnreadChat == 0 {
		return ""
	}
	var parts []string
	if s.FriendPending > 0 {
		parts = append(parts, fmt.Sprintf("%d friend request(s)", s.FriendPending))
	}
	if s.IncomingShares > 0 {
		parts = append(parts, fmt.Sprintf("%d incoming share(s)", s.IncomingShares))
	}
	if s.UnreadChat > 0 {
		parts = append(parts, fmt.Sprintf("%d unread chat(s)", s.UnreadChat))
	}
	return accentStyle.Render("friends") + dimStyle.Render(" — "+strings.Join(parts, " · "))
}

// sortThreadsByUpdated returns the threads UpdatedAt-descending (stable for
// equal stamps so seeded fixtures render deterministically).
func sortThreadsByUpdated(ts []msg.ThreadMeta) []msg.ThreadMeta {
	out := make([]msg.ThreadMeta, len(ts))
	copy(out, ts)
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out
}

// relAge renders a compact "Nh ago"-style age for the last-synced line and the
// thread rows. Zero time → "never".
func relAge(t, now time.Time) string {
	if t.IsZero() {
		return "never"
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// lastSyncedLine renders the sync-age footer of the notification center. It is
// ALWAYS a normal dim line — a stale or never-synced store is an expected
// offline state, never an error (VAL-NOTIFY-009, DESIGN 14).
func (m Model) lastSyncedLine() string {
	if m.msgBadge.LastSyncedAt.IsZero() {
		return dimStyle.Render("last synced: never — messages sync when a transport is connected")
	}
	return dimStyle.Render("last synced " + relAge(m.msgBadge.LastSyncedAt, time.Now()))
}

// messagesView renders the notification center: threads UpdatedAt-desc with
// per-thread unread counts, then the last-synced line (VAL-NOTIFY-009). Pure
// formatting of pre-seeded model state.
func (m Model) messagesView() string {
	var lines []string
	title := panelTitleStyle.Render("Messages")
	if m.msgBadge.Total > 0 {
		title += dimStyle.Render("  — ") + okStyle.Render(fmt.Sprintf("%d unread", m.msgBadge.Total))
	} else {
		title += dimStyle.Render("  — no unread")
	}
	lines = append(lines, title, "")

	if m.msgDisabled {
		// Honest empty state after a consent revoke (CHAT-020, P13): never a
		// broken or silent view.
		lines = append(lines, msgDisabledLine(), "")
	}
	if len(m.msgThreads) == 0 && !m.msgDisabled {
		lines = append(lines, dimStyle.Render("no messages yet — replies and shares appear here"))
	}
	for i, t := range m.msgThreads {
		cursor := "  "
		if i == m.msgCursor {
			cursor = accentStyle.Render("> ")
		}
		dot := dotDimStyle.Render("○")
		count := ""
		if t.Unread > 0 {
			dot = dotGreenStyle.Render("●")
			count = okStyle.Render(fmt.Sprintf(" %d unread", t.Unread))
		}
		row := cursor + dot + " " + valueStyle.Render(t.ID) + count +
			dimStyle.Render("  · "+t.Kind+" · updated "+relAge(t.UpdatedAt, time.Now()))
		lines = append(lines, row)
	}
	if line := m.socialSummaryLine(); line != "" {
		lines = append(lines, "", line)
	}
	lines = append(lines, "", m.lastSyncedLine())
	if m.msgBadge.Degraded {
		lines = append(lines, dimStyle.Render("unread counts were rebuilt from the log — read cursors reset"))
	}
	if m.msgChatWired() && !m.msgDisabled {
		lines = append(lines, dimStyle.Render("n new message · F feedback · enter open · r refresh · P friends · esc back"))
	}
	return strings.Join(lines, "\n")
}

// threadView renders one thread's chat history: sender, age, delivery state
// (seq 0 = sending), and the plaintext body (SealedBody.Text at envelope_v
// "1"); sealed/undecodable bodies degrade to a dim placeholder (W-MSG-CHAT).
func (m Model) threadView() string {
	var lines []string
	lines = append(lines, panelTitleStyle.Render("Thread ")+valueStyle.Render(m.msgThreadID), "")
	if m.msgDisabled {
		lines = append(lines, msgDisabledLine())
		return strings.Join(lines, "\n")
	}
	if len(m.msgThreadMsgs) == 0 {
		lines = append(lines, dimStyle.Render("no messages in this thread yet"))
	}
	for _, mm := range m.msgThreadMsgs {
		var body msg.SealedBody
		text := ""
		if mm.EnvelopeV != "2" && len(mm.Body) > 0 && json.Unmarshal(mm.Body, &body) == nil {
			text = body.Text
			if text == "" && body.Rating != nil {
				// A feedback record: render its projection honestly.
				text = fmt.Sprintf("feedback %d/5 — %s", *body.Rating, body.Experience)
			}
		}
		if text == "" {
			text = dimStyle.Render("(no displayable text — a newer message type or a sealed body)")
		}
		meta := mm.From + " · " + relAge(mm.At, time.Now())
		if mm.Unsent() {
			// The seq==0 own-sent echo awaiting server ack (CHAT-001/006).
			meta += " · sending…"
		}
		lines = append(lines,
			dimStyle.Render(meta),
			"  "+valueStyle.Render(text),
			"")
	}
	if m.msgChatWired() {
		legend := "c reply · F feedback · esc back"
		// GAP-002 / #40: surface the import affordance only when this thread actually
		// carries an importable rec-share and the seam is wired (else it would be a
		// dead hint).
		if m.importFromShare != nil {
			if _, ok := latestShare(m.msgThreadMsgs); ok {
				legend = "c reply · F feedback · I import shared recs · esc back"
			}
		}
		lines = append(lines, dimStyle.Render(legend))
	}
	return strings.Join(lines, "\n")
}
