package tui

import (
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/registry"
)

// runCmds executes a tea.Cmd tree synchronously (expanding tea.Batch) and
// returns every produced message, so tests can drive the async seeding path
// deterministically.
func runCmds(c tea.Cmd) []tea.Msg {
	if c == nil {
		return nil
	}
	out := []tea.Msg{}
	queue := []tea.Cmd{c}
	for len(queue) > 0 {
		cmd := queue[0]
		queue = queue[1:]
		if cmd == nil {
			continue
		}
		m := cmd()
		if batch, ok := m.(tea.BatchMsg); ok {
			for _, bc := range batch {
				queue = append(queue, bc)
			}
			continue
		}
		if m != nil {
			out = append(out, m)
		}
	}
	return out
}

// apply feeds messages back through Update, returning the final model.
func apply(m Model, msgs ...tea.Msg) Model {
	for _, v := range msgs {
		nm, _ := m.Update(v)
		m = nm.(Model)
	}
	return m
}

func fixtureThreads(now time.Time) []msg.ThreadMeta {
	return []msg.ThreadMeta{
		{ID: "admin:dev1", Kind: "admin", ReadUpTo: 5, LastSeq: 7, Unread: 2, UpdatedAt: now.Add(-1 * time.Hour)},
		{ID: "peer:a+b", Kind: "peer", ReadUpTo: 3, LastSeq: 4, Unread: 1, UpdatedAt: now.Add(-10 * time.Minute)},
		{ID: "suggestion:zip", Kind: "suggestion", ReadUpTo: 9, LastSeq: 9, Unread: 0, UpdatedAt: now.Add(-26 * time.Hour)},
	}
}

func fixtureBadge(now time.Time) msg.Badge {
	return msg.Badge{
		Total:        3,
		PerThread:    map[string]int{"admin:dev1": 2, "peer:a+b": 1},
		NewestAt:     now.Add(-10 * time.Minute),
		LastSyncedAt: now.Add(-3 * time.Hour),
	}
}

// VAL-NOTIFY-006: 'M' (shift+m) opens the messages notification center from the
// dashboard via the global switch; lowercase 'm' still opens the recs menu.
func TestMessages_GlobalKeyM_OpensCenter_mStillOpensRecs(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 40

	nm, _ := m.Update(key('M'))
	mm := nm.(Model)
	if mm.view != viewMessages {
		t.Fatalf("'M' should open viewMessages, got view %d", mm.view)
	}
	if frame := plain(mm.messagesView()); !strings.Contains(frame, "Messages") {
		t.Errorf("messages frame should render the notification center title, got:\n%s", frame)
	}

	// esc returns to the dashboard, and 'm' STILL opens the recs menu (regression).
	back, _ := mm.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	bm := back.(Model)
	if bm.view != viewDashboard {
		t.Fatalf("esc should return to the dashboard, got view %d", bm.view)
	}
	recs, _ := bm.Update(key('m'))
	rm := recs.(Model)
	if rm.view != viewMenu {
		t.Fatalf("'m' must STILL open the recs menu (ADR-M8 no-collision), got view %d", rm.view)
	}
	if frame := plain(rm.menuBodyView()); !strings.Contains(frame, "cship statusline") {
		t.Errorf("recs menu should render the catalog, got:\n%s", frame)
	}

	// 'M' toggles the center closed again (Settings idiom).
	open, _ := bm.Update(key('M'))
	closed, _ := open.(Model).Update(key('M'))
	if closed.(Model).view != viewDashboard {
		t.Error("'M' from the center should return to the previous view")
	}
}

// VAL-NOTIFY-007: the badge renders in the bottom cluster from the PRE-SEEDED
// closure value; View() never calls the store. Seeding happens through Init's
// tea.Cmd (off the render path).
func TestMessages_BadgePreSeeded_ViewNeverCallsStore(t *testing.T) {
	now := time.Now()
	var calls atomic.Int64
	m := NewModel(fixtureSnapshot(), true)
	m.loadBadge = func() (msg.Badge, error) {
		calls.Add(1)
		return fixtureBadge(now), nil
	}
	m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 40})

	// Init returns the seeding command; executing it (as bubbletea would, in a
	// goroutine off the render path) performs the ONLY store read.
	m = apply(m, runCmds(m.Init())...)
	if got := calls.Load(); got != 1 {
		t.Fatalf("Init seeding should read the store exactly once, got %d", got)
	}
	if m.msgBadge.Total != 3 {
		t.Fatalf("badge not seeded: %+v", m.msgBadge)
	}

	// Render MANY frames: the badge glyph shows the pre-seeded count and the
	// store is never called again — View only formats m.msgBadgeStr.
	for i := 0; i < 50; i++ {
		frame := plain(m.View().Content)
		if !strings.Contains(frame, "● 3") {
			t.Fatalf("frame should show the unread badge glyph '● 3', got:\n%s", frame)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("View() must never call the badge closure (want 1 seeding call, got %d)", got)
	}

	// Clearing the badge clears the glyph (appear/clear round-trip).
	m = apply(m, msgBadgeMsg{badge: msg.Badge{}})
	if frame := plain(m.footerView()); strings.Contains(frame, "✉") {
		t.Errorf("zero badge should clear the glyph, got:\n%s", frame)
	}
}

// VAL-NOTIFY-007 (benchmark): the View-side badge path appends a pre-rendered
// string — zero allocations, far under the 0.5 ms budget. The formatting cost
// lives in setMsgBadge, which runs on the update path when the badge changes.
func TestMessages_ViewBadgeOverheadBudget(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "" {
		t.Skip("wall-clock render budget flakes on shared CI runners; enforced locally + pre-push (make ci)")
	}
	now := time.Now()
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 40
	mp := &m
	mp.setMsgBadge(fixtureBadge(now))

	frag := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			// The exact render-site work in footerView: a conditional read of the
			// pre-rendered fragment.
			if m.msgBadgeStr != "" {
				_ = m.msgBadgeStr
			}
		}
	})
	if a := frag.AllocsPerOp(); a != 0 {
		t.Errorf("badge render path must be allocation-free, got %d allocs/op", a)
	}
	if ns := frag.NsPerOp(); ns > 500_000 {
		t.Errorf("badge render path %d ns/op exceeds the 0.5 ms budget", ns)
	}

	// Whole-footer overhead: footer WITH badge minus footer WITHOUT stays under
	// the 0.5 ms View-overhead budget.
	withBadge := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = m.footerView()
		}
	})
	m2 := NewModel(fixtureSnapshot(), true)
	m2.width, m2.height = 120, 40
	without := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = m2.footerView()
		}
	})
	if overhead := withBadge.NsPerOp() - without.NsPerOp(); overhead > 500_000 {
		t.Errorf("View badge overhead %d ns/op exceeds the 0.5 ms budget", overhead)
	}
}

// VAL-NOTIFY-008: while a compose form owns input, an inbound message is a
// SILENT badge increment — no toast, no stolen keystroke, no compose redraw.
func TestMessages_InboundDuringCompose_SilentIncrement(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 40
	m.view = viewAuthoring
	ra := NewRecAuthor(func(rec registry.Recommendation) (string, error) { return "", nil })
	m.authoring = &ra

	// Type into the form — the compose short-circuit routes keys to it first.
	m = apply(m, key('h'), key('i'))
	before := plain(m.authoring.bodyView())
	if !strings.Contains(before, "hi") {
		t.Fatalf("typed text should be in the compose buffer, got:\n%s", before)
	}

	// An inbound message arrives mid-compose (badge grows 0 → 2).
	m = apply(m, msgBadgeMsg{badge: msg.Badge{Total: 2, PerThread: map[string]int{"admin:dev1": 2}}})
	if m.msgToast != "" {
		t.Errorf("inbound during compose must NOT raise a toast, got %q", m.msgToast)
	}
	if m.msgBadge.Total != 2 || !strings.Contains(plain(m.msgBadgeStr), "● 2") {
		t.Errorf("badge should increment silently, got %+v / %q", m.msgBadge, m.msgBadgeStr)
	}
	if after := plain(m.authoring.bodyView()); after != before {
		t.Errorf("compose buffer redrawn/changed by the inbound message:\nbefore:\n%s\nafter:\n%s", before, after)
	}

	// Typing continues uninterrupted — the next key still lands in the form.
	m = apply(m, key('!'))
	if got := plain(m.authoring.bodyView()); !strings.Contains(got, "hi!") {
		t.Errorf("keystroke after the inbound message should land in the form, got:\n%s", got)
	}

	// The same arrival OUTSIDE compose raises the toast (contrast case).
	m2 := NewModel(fixtureSnapshot(), true)
	m2.width, m2.height = 120, 40
	m2 = apply(m2, msgBadgeMsg{badge: msg.Badge{Total: 1, PerThread: map[string]int{"admin:dev1": 1}}})
	if !strings.Contains(plain(m2.msgToast), "new reply") {
		t.Errorf("inbound outside compose should raise the 'new reply' toast, got %q", m2.msgToast)
	}
}

// VAL-NOTIFY-009: the notification center lists threads UpdatedAt-descending
// with per-thread unread counts and a NORMAL (dim, non-error) last-synced line.
func TestMessages_CenterSortedCountsAndLastSynced(t *testing.T) {
	now := time.Now()
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 40
	m.view = viewMessages
	// Seed deliberately unsorted.
	ts := fixtureThreads(now)
	unsorted := []msg.ThreadMeta{ts[2], ts[0], ts[1]}
	m = apply(m, msgThreadsMsg{threads: unsorted, badge: fixtureBadge(now)})

	frame := plain(m.messagesView())
	iPeer := strings.Index(frame, "peer:a+b")
	iAdmin := strings.Index(frame, "admin:dev1")
	iSugg := strings.Index(frame, "suggestion:zip")
	if iPeer < 0 || iAdmin < 0 || iSugg < 0 {
		t.Fatalf("all threads should render, got:\n%s", frame)
	}
	if !(iPeer < iAdmin && iAdmin < iSugg) {
		t.Errorf("threads must sort UpdatedAt-desc (peer < admin < suggestion), got:\n%s", frame)
	}
	if !strings.Contains(frame, "2 unread") || !strings.Contains(frame, "1 unread") {
		t.Errorf("per-thread unread counts missing:\n%s", frame)
	}
	if !strings.Contains(frame, "last synced 3h ago") {
		t.Errorf("stale sync should render as 'last synced 3h ago', got:\n%s", frame)
	}
	// NORMAL state: the styled line is the dim style, and no error wording appears.
	if !strings.Contains(m.messagesView(), dimStyle.Render("last synced 3h ago")) {
		t.Error("last-synced must render in the dim NORMAL style, not an error style")
	}
	for _, bad := range []string{"error", "ERROR", "failed", "offline!"} {
		if strings.Contains(frame, bad) {
			t.Errorf("stale sync must never render as an error, found %q in:\n%s", bad, frame)
		}
	}

	// Never-synced is also a normal state.
	m2 := m
	b := fixtureBadge(now)
	b.LastSyncedAt = time.Time{}
	mp := &m2
	mp.setMsgBadge(b)
	if got := plain(m2.lastSyncedLine()); !strings.Contains(got, "never") {
		t.Errorf("zero LastSyncedAt should render 'never', got %q", got)
	}
}

// VAL-NOTIFY-010: transient toasts ("message sent" / "new reply") show in the
// bottom cluster and clear on the next keypress (submitNotice idiom).
func TestMessages_ToastShowsAndClearsOnKeypress(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 40

	m = apply(m, msgSentMsg{})
	if !strings.Contains(plain(m.msgToast), "message sent") {
		t.Fatalf("sending should raise the 'message sent' toast, got %q", m.msgToast)
	}
	if !strings.Contains(plain(m.bottomClusterView()), "message sent") {
		t.Error("the toast should render in the bottom cluster")
	}

	m = apply(m, key('j'))
	if m.msgToast != "" {
		t.Errorf("any keypress should clear the toast, got %q", m.msgToast)
	}
	if strings.Contains(plain(m.bottomClusterView()), "message sent") {
		t.Error("the toast should be gone from the frame after a keypress")
	}

	// "new reply" variant.
	m = apply(m, msgBadgeMsg{badge: msg.Badge{Total: 1, PerThread: map[string]int{"peer:a+b": 1}}})
	if !strings.Contains(plain(m.msgToast), "new reply") {
		t.Fatalf("an inbound reply should raise the 'new reply' toast, got %q", m.msgToast)
	}
	m = apply(m, key('k'))
	if m.msgToast != "" {
		t.Error("the reply toast should clear on the next keypress")
	}
}

// VAL-NOTIFY-012: the refresh runs in a tea.Cmd goroutine; View() renders
// promptly while the transport is blocked.
func TestMessages_RefreshOffRenderPath_ViewNeverBlocks(t *testing.T) {
	now := time.Now()
	block := make(chan struct{})
	var pulls atomic.Int64
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 40
	m.loadBadge = func() (msg.Badge, error) { return fixtureBadge(now), nil }
	m.loadThreads = func() ([]msg.ThreadMeta, error) { return fixtureThreads(now), nil }
	m.syncInbox = func() error {
		pulls.Add(1)
		<-block // a slow/blocked transport
		return nil
	}
	m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m.view = viewMessages

	nm, cmd := m.updateMessages(key('r'))
	m = nm.(Model)
	if cmd == nil {
		t.Fatal("'r' should dispatch a refresh command")
	}
	if !m.msgSyncing {
		t.Fatal("refresh should mark the single-flight guard")
	}

	// Run the refresh as bubbletea would — in its own goroutine.
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()

	// While the transport hangs, View() must still render promptly.
	start := time.Now()
	frame := plain(m.View().Content)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("View() blocked for %v while a refresh was in flight", d)
	}
	if !strings.Contains(frame, "Messages") {
		t.Errorf("frame should render while the refresh is in flight:\n%s", frame)
	}

	close(block) // transport completes
	res := <-done
	m = apply(m, res)
	if m.msgSyncing {
		t.Error("sync-done should drop the single-flight guard")
	}
	if m.msgBadge.Total != 3 {
		t.Errorf("refresh should apply the fresh badge, got %+v", m.msgBadge)
	}
}

// VAL-NOTIFY-013: entering a thread from the center calls the injected
// MarkRead(id, LastSeq) and the per-thread unread drops to 0.
func TestMessages_EnterThreadMarksRead(t *testing.T) {
	now := time.Now()
	var gotID string
	var gotUpto int64
	cleared := fixtureBadge(now)
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 40
	m.markRead = func(id string, upto int64) error {
		gotID, gotUpto = id, upto
		return nil
	}
	m.loadBadge = func() (msg.Badge, error) {
		// The authoritative post-mark-read badge: the peer thread cleared.
		return msg.Badge{Total: 2, PerThread: map[string]int{"admin:dev1": 2}, LastSyncedAt: cleared.LastSyncedAt}, nil
	}
	m.view = viewMessages
	m = apply(m, msgThreadsMsg{threads: fixtureThreads(now), badge: fixtureBadge(now)})

	// Cursor 0 = the newest thread (peer:a+b, unread 1, LastSeq 4).
	nm, cmd := m.updateMessages(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = nm.(Model)
	if m.view != viewThread || m.msgThreadID != "peer:a+b" {
		t.Fatalf("enter should open the selected thread, got view %d id %q", m.view, m.msgThreadID)
	}
	m = apply(m, runCmds(cmd)...)

	if gotID != "peer:a+b" || gotUpto != 4 {
		t.Errorf("MarkRead should be called with (peer:a+b, LastSeq 4), got (%q, %d)", gotID, gotUpto)
	}
	if m.msgBadge.Total != 2 {
		t.Errorf("badge should drop to 2 after mark-read, got %+v", m.msgBadge)
	}
	if m.msgBadge.PerThread["peer:a+b"] != 0 {
		t.Errorf("per-thread unread should be 0 after entry, got %d", m.msgBadge.PerThread["peer:a+b"])
	}
	// The list row echoes the clear too.
	for _, th := range m.msgThreads {
		if th.ID == "peer:a+b" && th.Unread != 0 {
			t.Errorf("thread row unread should clear on entry, got %d", th.Unread)
		}
	}
}

// VAL-NOTIFY-011 (model half): the resume keys round-trip so a dev re-exec
// reopens the inbox; "thread" lands on the center (never a dead view). The
// real-binary half is TestPTY_MessagesResumeView.
func TestMessages_ResumeViewRoundTrip(t *testing.T) {
	if got := viewKey(viewMessages); got != "messages" {
		t.Errorf("viewKey(viewMessages) = %q, want messages", got)
	}
	if got := viewKey(viewThread); got != "thread" {
		t.Errorf("viewKey(viewThread) = %q, want thread", got)
	}
	if got := viewFromKey("messages"); got != viewMessages {
		t.Errorf("viewFromKey(messages) = %d, want viewMessages", got)
	}
	if got := viewFromKey("thread"); got != viewMessages {
		t.Errorf("viewFromKey(thread) = %d, want viewMessages (center, never a dead view)", got)
	}
}

// ADR-M8: the 'M' binding is documented — the help overlay's global keys list
// the messages notification center alongside the existing bindings.
func TestMessages_HelpDocumentsMKey(t *testing.T) {
	found := false
	for _, b := range globalBindings() {
		if b.keys == "M" && strings.Contains(b.desc, "messages") {
			found = true
		}
	}
	if !found {
		t.Error("global help bindings must document 'M' → messages (ADR-M8)")
	}
}

// VAL-NOTIFY-015: a refresh already in flight is never re-issued — the
// single-flight guard coalesces concurrent triggers to ONE transport pull.
func TestMessages_RefreshSingleFlight(t *testing.T) {
	now := time.Now()
	block := make(chan struct{})
	var pulls atomic.Int64
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 40
	m.loadBadge = func() (msg.Badge, error) { return fixtureBadge(now), nil }
	m.loadThreads = func() ([]msg.ThreadMeta, error) { return fixtureThreads(now), nil }
	m.syncInbox = func() error {
		pulls.Add(1)
		<-block
		return nil
	}
	m.view = viewMessages

	nm, first := m.updateMessages(key('r'))
	m = nm.(Model)
	if first == nil {
		t.Fatal("first 'r' should dispatch the refresh")
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- first() }()

	// A second and third trigger while the first is in flight: suppressed.
	nm2, second := m.updateMessages(key('r'))
	m = nm2.(Model)
	if second != nil {
		t.Error("second 'r' while in flight must be coalesced (nil cmd)")
	}
	if c := m.msgRefreshCmd(); c != nil {
		t.Error("msgRefreshCmd must return nil while a refresh is in flight (watch-tick path)")
	}

	close(block)
	m = apply(m, <-done)
	if got := pulls.Load(); got != 1 {
		t.Fatalf("exactly ONE transport pull must run, got %d", got)
	}

	// After completion the guard resets: a new refresh dispatches again.
	nm3, third := m.updateMessages(key('r'))
	_ = nm3
	if third == nil {
		t.Error("refresh after completion should dispatch again (guard reset)")
	}
	close2 := make(chan tea.Msg, 1)
	go func() { close2 <- third() }()
	// Unblock instantly for cleanup: syncInbox blocks on the CLOSED channel, so
	// it returns immediately now.
	<-close2
	if got := pulls.Load(); got != 2 {
		t.Errorf("post-completion refresh should pull again, got %d", got)
	}
}
