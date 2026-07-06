package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/msg"
)

// W-MSG-CHAT teatest evidence (VAL-CHAT-013/020 + the chat compose frames):
// programmatic keypresses against the REAL internal/core/msg store wired
// through the exact main.go closure shapes — no mocked consent, no mocked
// sends. The PTY half of the tui-evidence contract lives in
// cmd/tokenomics/chat_pty_test.go.

// newChatModel builds a Model wired over a real store in a temp config dir —
// the same closure wiring main.go performs (SendMessage stamps From, CHAT-006).
func newChatModel(t *testing.T, devID string) (Model, *msg.Store) {
	t.Helper()
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", base)
	if err := os.MkdirAll(filepath.Join(base, "tokenomics"), 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := msg.OpenStore(msg.StoreName)
	if err != nil {
		t.Fatal(err)
	}

	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 40
	m.loadBadge = store.Unread
	m.loadThreads = store.Threads
	m.loadThread = func(threadID string, since int64) ([]msg.Message, error) {
		var ptrs []*msg.Message
		if since == 0 {
			ptrs = store.Inbox(threadID)
		} else {
			ptrs = store.InboxSince(threadID, since)
		}
		out := make([]msg.Message, len(ptrs))
		for i, p := range ptrs {
			out[i] = *p
		}
		return out, nil
	}
	m.markRead = store.MarkRead
	m.sendMessage = func(threadID, kind string, body msg.SealedBody) error {
		mm, err := msg.Compose(nil, kind, threadID, body)
		if err != nil {
			return err
		}
		mm.From = devID
		_, err = store.Send(mm)
		return err
	}
	m.chatConsent = store.ChatConsent
	m.grantChatConsent = func() error { return store.SetChatConsent(true) }
	m.selfThread = func() string { return msg.AdminThread(devID) }
	return m, store
}

// typeInto feeds a string through Update as individual key presses (the
// compose short-circuit owns them while a form is open).
func typeInto(t *testing.T, m Model, s string) Model {
	t.Helper()
	for _, r := range s {
		m = apply(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return m
}

// VAL-CHAT-013: chat consent defaults OFF; the FIRST compose raises the
// one-time consent prompt; granting it lets the send proceed; a second compose
// raises no further prompt.
func TestChat013_FirstComposeConsentPromptGrantSend(t *testing.T) {
	m, store := newChatModel(t, "dev-t")

	// Consent has never been decided (default OFF, no dead settings toggle).
	if _, set := store.ChatConsent(); set {
		t.Fatal("fixture: chat consent must start undecided")
	}

	// Open the notification center, then the first compose.
	nm, _ := m.Update(key('M'))
	m = nm.(Model)
	m = apply(m, key('n'))
	if m.msgCompose == nil || !m.msgCompose.consentPrompt {
		t.Fatal("first compose must raise the one-time consent prompt (CHAT-013)")
	}
	frame := plain(m.View().Content)
	if !strings.Contains(frame, "Enable secure messaging") || !strings.Contains(frame, "OPT-IN") {
		t.Fatalf("consent prompt frame missing the opt-in copy:\n%s", frame)
	}

	// Grant: y flips the enumerated scope and proceeds into the form.
	m = apply(m, key('y'))
	if m.msgCompose == nil || m.msgCompose.consentPrompt {
		t.Fatal("granting must dismiss the prompt and keep the compose open")
	}
	if granted, set := store.ChatConsent(); !granted || !set {
		t.Fatal("grant did not persist the chat scope")
	}

	// The send then proceeds: type + ctrl+s lands a seq==0 outbox record.
	m = typeInto(t, m, "please roll out compaction")
	m = apply(m, kCtrlS)
	if m.msgCompose != nil {
		t.Fatalf("send did not complete; compose still open (err=%q)", m.msgToast)
	}
	out := store.Outbox()
	if len(out) != 1 || out[0].ThreadID != msg.AdminThread("dev-t") || out[0].Seq != 0 {
		t.Fatalf("send did not enqueue the admin-thread outbox record: %+v", out)
	}
	if out[0].From != "dev-t" {
		t.Fatalf("From = %q, want the DI-stamped dev id (CHAT-006)", out[0].From)
	}
	if !strings.Contains(plain(m.msgToast), "message sent") {
		t.Errorf("no 'message sent' toast after the send, got %q", m.msgToast)
	}

	// A SECOND compose raises no further prompt (one-time).
	m = apply(m, key('n'))
	if m.msgCompose == nil || m.msgCompose.consentPrompt {
		t.Fatal("second compose must open straight into the form — the prompt is one-time")
	}
}

// VAL-CHAT-013 (decline half): refusing the prompt cancels the compose and
// leaves the scope undecided, so messaging stays default-OFF and the next
// compose asks again.
func TestChat013_DecliningPromptLeavesScopeUnset(t *testing.T) {
	m, store := newChatModel(t, "dev-t")
	nm, _ := m.Update(key('M'))
	m = nm.(Model)

	m = apply(m, key('n'), key('q')) // any non-y key declines
	if m.msgCompose != nil {
		t.Fatal("declining must close the compose")
	}
	if _, set := store.ChatConsent(); set {
		t.Fatal("declining must leave the scope UNDECIDED (still opt-in later)")
	}
	// Nothing was sent.
	if got := len(store.Outbox()); got != 0 {
		t.Fatalf("declined compose still enqueued %d records", got)
	}
	// The next compose asks again.
	m = apply(m, key('n'))
	if m.msgCompose == nil || !m.msgCompose.consentPrompt {
		t.Fatal("after a decline the next compose must raise the prompt again")
	}
}

// VAL-CHAT-020: after a revoke, new sends are blocked at the store AND the
// surface renders the honest "messaging disabled" empty state.
func TestChat020_RevokeBlocksSendAndShowsDisabledState(t *testing.T) {
	m, store := newChatModel(t, "dev-t")

	// Grant, then revoke (the DESIGN 10 lifecycle).
	if err := store.SetChatConsent(true); err != nil {
		t.Fatal(err)
	}
	if err := store.SetChatConsent(false); err != nil {
		t.Fatal(err)
	}

	// Opening the center seeds the disabled state and renders it.
	nm, _ := m.Update(key('M'))
	m = nm.(Model)
	if !m.msgDisabled {
		t.Fatal("opening messages after a revoke must seed the disabled state")
	}
	frame := plain(m.View().Content)
	if !strings.Contains(frame, "messaging disabled") {
		t.Fatalf("frame does not render the honest empty state (CHAT-020):\n%s", frame)
	}

	// A compose attempt is refused — no form opens, the state persists.
	m = apply(m, key('n'))
	if m.msgCompose != nil {
		t.Fatal("compose must not open while messaging is disabled")
	}
	if frame := plain(m.View().Content); !strings.Contains(frame, "messaging disabled") {
		t.Fatalf("disabled state lost after the compose attempt:\n%s", frame)
	}

	// The send path is blocked at the store write (not just the UI).
	err := m.sendMessage(msg.AdminThread("dev-t"), "chat", msg.SealedBody{Text: "x"})
	if err != msg.ErrMessagingDisabled {
		t.Fatalf("store write after revoke: err=%v, want ErrMessagingDisabled", err)
	}
	if got := len(store.Outbox()); got != 0 {
		t.Fatalf("revoked send still enqueued %d records", got)
	}
}

// VAL-CHAT-020 (mid-compose revoke): a compose opened while granted whose
// consent is revoked externally (e.g. `msg consent revoke` in another
// terminal) has its submit blocked and lands on the disabled state.
func TestChat020_MidComposeRevokeBlocksSubmit(t *testing.T) {
	m, store := newChatModel(t, "dev-t")
	if err := store.SetChatConsent(true); err != nil {
		t.Fatal(err)
	}
	nm, _ := m.Update(key('M'))
	m = nm.(Model)
	m = apply(m, key('n'))
	if m.msgCompose == nil || m.msgCompose.consentPrompt {
		t.Fatal("granted compose must open straight into the form")
	}
	m = typeInto(t, m, "racing a revoke")

	if err := store.SetChatConsent(false); err != nil { // external revoke
		t.Fatal(err)
	}
	m = apply(m, kCtrlS)
	if m.msgCompose != nil {
		t.Fatal("blocked submit must close the compose")
	}
	if !m.msgDisabled {
		t.Fatal("blocked submit must land on the disabled state")
	}
	if got := len(store.Outbox()); got != 0 {
		t.Fatalf("blocked submit still enqueued %d records", got)
	}
	if frame := plain(m.View().Content); !strings.Contains(frame, "messaging disabled") {
		t.Fatalf("frame does not render the disabled state after the blocked submit:\n%s", frame)
	}
}

// Chat frames: entering a thread renders the threaded history (admin reply +
// own seq==0 echo with its "sending…" delivery state), and 'c' composes a
// reply into THAT thread.
func TestChat_ThreadHistoryAndReplyCompose(t *testing.T) {
	m, store := newChatModel(t, "dev-t")
	if err := store.SetChatConsent(true); err != nil {
		t.Fatal(err)
	}
	thread := msg.AdminThread("dev-t")

	// Seed: an admin reply (inbound, seq 1) — the bi-directional half.
	if _, err := store.Ingest([]msg.Message{{
		SchemaVersion: msg.CurrentSchemaVersion, Seq: 1, ThreadID: thread, From: "admin",
		Kind: "chat", EnvelopeV: "1", Body: []byte(`{"text":"rolled out org-wide"}`),
		ClientUUID: "admin-r1",
	}}); err != nil {
		t.Fatal(err)
	}

	// Open the center (threads seed through the cmd pipeline), enter the thread.
	nm, _ := m.Update(key('M'))
	m = nm.(Model)
	m = apply(m, runCmds(m.loadThreadsCmd())...)
	if len(m.msgThreads) != 1 {
		t.Fatalf("threads = %d, want the seeded admin thread", len(m.msgThreads))
	}
	next, cmd := m.updateMessages(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(Model)
	m = apply(m, runCmds(cmd)...)
	if m.view != viewThread || m.msgThreadID != thread {
		t.Fatalf("enter did not open the thread: view=%d id=%q", m.view, m.msgThreadID)
	}
	frame := plain(m.View().Content)
	if !strings.Contains(frame, "rolled out org-wide") || !strings.Contains(frame, "admin") {
		t.Fatalf("thread frame missing the admin reply:\n%s", frame)
	}

	// 'c' composes a reply INTO this thread; after send the echo is visible.
	m = apply(m, key('c'))
	if m.msgCompose == nil || m.msgCompose.threadID != thread {
		t.Fatalf("reply compose not bound to the open thread: %+v", m.msgCompose)
	}
	m = typeInto(t, m, "thanks — confirmed")
	next2, cmd2 := m.submitMsgCompose()
	m = next2.(Model)
	m = apply(m, runCmds(cmd2)...)
	frame = plain(m.View().Content)
	if !strings.Contains(frame, "thanks — confirmed") {
		t.Fatalf("thread frame missing the just-sent echo:\n%s", frame)
	}
	if !strings.Contains(frame, "sending…") {
		t.Fatalf("seq==0 echo missing its delivery state:\n%s", frame)
	}
}

// The compose short-circuit: while a form is open, typed characters that are
// global shortcuts ('q', 'f', 'M', …) edit the form instead of firing actions,
// and an inbound message stays a silent badge increment (VAL-NOTIFY-008).
func TestChat_ComposeOwnsKeyboard(t *testing.T) {
	m, store := newChatModel(t, "dev-t")
	if err := store.SetChatConsent(true); err != nil {
		t.Fatal(err)
	}
	nm, _ := m.Update(key('M'))
	m = nm.(Model)
	m = apply(m, key('n'))
	if m.msgCompose == nil {
		t.Fatal("compose did not open")
	}

	m = typeInto(t, m, "qfM") // all global keys — must become text
	if m.quitting {
		t.Fatal("'q' during compose quit the app — the short-circuit is broken")
	}
	m.msgCompose.refresh()
	if got := m.msgCompose.draft.text; got != "qfM" {
		t.Fatalf("typed text = %q, want the raw characters", got)
	}
	if !m.composeOwnsInput() {
		t.Fatal("composeOwnsInput must report true while the form is open")
	}

	// An inbound badge growth while composing: silent increment, no toast.
	m.setMsgBadge(msg.Badge{Total: m.msgBadge.Total + 1})
	if m.msgToast != "" {
		t.Fatal("inbound toast fired during compose — must stay a silent badge increment")
	}
}

// The feedback form: rating select + experience textarea + optional rec scope
// submit a kind:feedback message whose SealedBody carries Rating/Experience/
// RecScope (the TUI half of CHAT-002's capability).
func TestChat_FeedbackComposeCarriesRatingExperienceScope(t *testing.T) {
	m, store := newChatModel(t, "dev-t")
	if err := store.SetChatConsent(true); err != nil {
		t.Fatal(err)
	}
	nm, _ := m.Update(key('M'))
	m = nm.(Model)
	m = apply(m, key('F'))
	if m.msgCompose == nil || m.msgCompose.kind != "feedback" {
		t.Fatal("'F' must open the feedback compose")
	}

	// Rating: default cursor sits at 3; two downs = 5.
	m = apply(m, kDown, kDown)
	// Tab to experience, type; tab to rec scope, type.
	m = apply(m, kTab)
	m = typeInto(t, m, "saved us real money")
	m = apply(m, kTab)
	m = typeInto(t, m, "auto-compaction")
	m = apply(m, kCtrlS)
	if m.msgCompose != nil {
		t.Fatalf("feedback send did not complete (toast=%q)", m.msgToast)
	}

	out := store.Outbox()
	if len(out) != 1 || out[0].Kind != "feedback" {
		t.Fatalf("outbox = %+v, want one kind:feedback record", out)
	}
	sb, err := msg.DecodeBody(out[0].EnvelopeV, out[0].Body)
	if err != nil {
		t.Fatal(err)
	}
	if sb.Rating == nil || *sb.Rating != 5 || sb.Experience != "saved us real money" || sb.RecScope != "auto-compaction" {
		t.Fatalf("feedback body = %+v, want rating 5 / experience / rec scope", sb)
	}
}
