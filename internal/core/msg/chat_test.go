package msg

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"tokenomics/internal/core/registry"
)

// grantChat flips the store's chat scope on (the DI/product surfaces do this
// through the one-time opt-in prompt / `msg consent grant`).
func grantChat(t *testing.T, s *Store) {
	t.Helper()
	if err := s.SetChatConsent(true); err != nil {
		t.Fatal(err)
	}
}

// chatAuthoredRec returns a minimal valid authored rec for suggestion tests.
func chatAuthoredRec(t *testing.T, title string) registry.Recommendation {
	t.Helper()
	r := registry.Recommendation{
		ID:                  registry.Slugify(title),
		Title:               title,
		Category:            "workflow",
		EffectiveMultiplier: 1.4,
		Description:         "A fixture recommendation for chat-track tests.",
	}
	r.NormalizeAuthored()
	if err := r.Validate(); err != nil {
		t.Fatalf("fixture rec invalid: %v", err)
	}
	return r
}

// TestChat001_SendIsLocalOutboxFirstOfflineSafe: a dev->admin send (kind chat
// or feedback) is enqueued to "admin:<dev>" as a local outbox NDJSON record
// with Seq==0 immediately, before any network I/O — no transport exists at
// all in this test, so composing works fully offline (VAL-CHAT-001).
func TestChat001_SendIsLocalOutboxFirstOfflineSafe(t *testing.T) {
	logPath := setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	grantChat(t, s)
	thread := AdminThread("dev-a")

	chat, err := Chat("please enable auto-compaction org-wide", thread)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Send(chat); err != nil {
		t.Fatalf("chat send: %v", err)
	}
	fb, err := Feedback(4, "compaction saved us real money", "", thread)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Send(fb); err != nil {
		t.Fatalf("feedback send: %v", err)
	}

	out := s.Outbox()
	if len(out) != 2 {
		t.Fatalf("outbox = %d records, want 2", len(out))
	}
	for _, m := range out {
		if m.Seq != 0 {
			t.Errorf("outbox record %s has seq %d, want the 0 unsent sentinel", m.Kind, m.Seq)
		}
		if m.ThreadID != thread {
			t.Errorf("outbox record %s thread = %q, want %q", m.Kind, m.ThreadID, thread)
		}
	}

	// The record hit the NDJSON log synchronously (offline-safe): the disk
	// already holds both lines with seq 0.
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("outbox not on disk: %v", err)
	}
	if got := strings.Count(string(raw), `"seq":0`); got != 2 {
		t.Fatalf("disk log has %d seq==0 lines, want 2:\n%s", got, raw)
	}

	// Offline-safe across restart: a fresh open rebuilds the same outbox.
	s2, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(s2.Outbox()); got != 2 {
		t.Fatalf("reopened outbox = %d, want 2", got)
	}
}

// TestChat002_FeedbackGeneralAndRecScoped: Feedback sets SealedBody.Rating and
// .Experience and distinguishes general (recScope "") from rec-scoped
// feedback, while the thread stays "admin:<dev>" (VAL-CHAT-002).
func TestChat002_FeedbackGeneralAndRecScoped(t *testing.T) {
	thread := AdminThread("dev-a")

	general, err := Feedback(5, "the projection view paid for itself", "", thread)
	if err != nil {
		t.Fatal(err)
	}
	scoped, err := Feedback(2, "this rec broke my shell prompt", "auto-compaction", thread)
	if err != nil {
		t.Fatal(err)
	}

	for name, m := range map[string]Message{"general": general, "scoped": scoped} {
		sb, err := DecodeBody(m.EnvelopeV, m.Body)
		if err != nil {
			t.Fatalf("%s: decode: %v", name, err)
		}
		if sb.Rating == nil || sb.Experience == "" {
			t.Fatalf("%s: SealedBody rating/experience not set: %+v", name, sb)
		}
		if m.ThreadID != thread {
			t.Errorf("%s: thread = %q, want %q", name, m.ThreadID, thread)
		}
	}
	gb, _ := DecodeBody(general.EnvelopeV, general.Body)
	if gb.RecScope != "" {
		t.Errorf("general feedback RecScope = %q, want \"\"", gb.RecScope)
	}
	sbod, _ := DecodeBody(scoped.EnvelopeV, scoped.Body)
	if sbod.RecScope != "auto-compaction" {
		t.Errorf("scoped feedback RecScope = %q, want the rec id", sbod.RecScope)
	}
	if *gb.Rating != 5 || *sbod.Rating != 2 {
		t.Errorf("ratings = %d/%d, want 5/2", *gb.Rating, *sbod.Rating)
	}
}

// TestChat003_FeedbackValidatedAtSendAndIngest: rating outside 1..5 or an
// over-4KB experience is rejected at Enqueue (no record stored) AND a crafted
// bad-rating ingest is rejected without badge-counting (VAL-CHAT-003, P16
// defense-in-depth at both ends).
func TestChat003_FeedbackValidatedAtSendAndIngest(t *testing.T) {
	logPath := setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	grantChat(t, s)
	thread := AdminThread("dev-a")

	// Helper-level rejection: no message is even built.
	if _, err := Feedback(0, "x", "", thread); err == nil {
		t.Error("rating 0 accepted by Feedback, want error")
	}
	if _, err := Feedback(7, "x", "", thread); err == nil {
		t.Error("rating 7 accepted by Feedback, want error")
	}
	if _, err := Feedback(3, strings.Repeat("a", MaxExperienceBytes+1), "", thread); err == nil {
		t.Error("over-4KB experience accepted by Feedback, want error")
	}

	// Enqueue-level rejection for crafted messages that bypass the helper.
	for name, body := range map[string]string{
		"rating0": `{"rating":0,"experience":"x"}`,
		"rating7": `{"rating":7,"experience":"x"}`,
		"bigexp":  `{"rating":3,"experience":"` + strings.Repeat("a", MaxExperienceBytes+1) + `"}`,
	} {
		m := Message{
			SchemaVersion: CurrentSchemaVersion, ThreadID: thread, Kind: "feedback",
			EnvelopeV: "1", Body: []byte(body), ClientUUID: "crafted-" + name,
		}
		if _, err := s.Enqueue(m); err == nil {
			t.Errorf("%s: crafted bad feedback accepted at Enqueue", name)
		}
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		raw, _ := os.ReadFile(logPath)
		if len(strings.TrimSpace(string(raw))) != 0 {
			t.Fatalf("rejected sends left records on disk:\n%s", raw)
		}
	}

	// Ingest-level rejection: a crafted inbound bad rating never lands and
	// never badge-counts.
	bad := Message{
		SchemaVersion: CurrentSchemaVersion, Seq: 1, ThreadID: thread, From: "admin",
		Kind: "feedback", EnvelopeV: "1", Body: []byte(`{"rating":9,"experience":"x"}`),
		ClientUUID: "crafted-ingest",
	}
	applied, err := s.Ingest([]Message{bad})
	if applied != 0 || err == nil {
		t.Fatalf("crafted ingest: applied=%d err=%v, want 0 + error", applied, err)
	}
	b, _ := s.Unread()
	if b.Total != 0 {
		t.Fatalf("crafted ingest badge-counted: total=%d, want 0", b.Total)
	}
}

// TestChat004_AdminReplyThreadedAndUnread: an admin reply arriving via Ingest
// is threaded under "admin:<dev>" and increments that thread's Unread — the
// bi-directional dev<->admin chat (VAL-CHAT-004).
func TestChat004_AdminReplyThreadedAndUnread(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	thread := AdminThread("dev-a")
	before, _ := s.Unread()

	reply := Message{
		SchemaVersion: CurrentSchemaVersion, Seq: 1, ThreadID: thread, From: "admin",
		Kind: "chat", EnvelopeV: "1", Body: []byte(`{"text":"rolled out org-wide, thanks"}`),
		ClientUUID: "admin-reply-1",
	}
	applied, err := s.Ingest([]Message{reply})
	if applied != 1 || err != nil {
		t.Fatalf("ingest admin reply: applied=%d err=%v", applied, err)
	}

	inbox := s.Inbox(thread)
	if len(inbox) != 1 || inbox[0].From != "admin" || inbox[0].Seq != 1 {
		t.Fatalf("admin reply not threaded under %s: %+v", thread, inbox)
	}
	after, _ := s.Unread()
	if after.PerThread[thread] != before.PerThread[thread]+1 {
		t.Fatalf("unread for %s = %d, want +1 over %d", thread, after.PerThread[thread], before.PerThread[thread])
	}
}

// TestChat005_HelpersTakeExplicitThreadID: Feedback, Suggestion, and Share
// take an explicit threadID and carry exactly it — core/msg never derives
// self (VAL-CHAT-005; the DI layer computes Identity.OrgAdminThread()).
func TestChat005_HelpersTakeExplicitThreadID(t *testing.T) {
	adminThread := AdminThread("dev-injected")
	fb, err := Feedback(4, "good", "", adminThread)
	if err != nil {
		t.Fatal(err)
	}
	if fb.ThreadID != adminThread {
		t.Errorf("Feedback thread = %q, want the injected %q", fb.ThreadID, adminThread)
	}

	rec := chatAuthoredRec(t, "Prompt Cache Warmers")
	suggThread := SuggestionThread(rec.Title) // the canonical injected id
	sg, err := Suggestion(rec, suggThread)
	if err != nil {
		t.Fatal(err)
	}
	if sg.ThreadID != suggThread {
		t.Errorf("Suggestion thread = %q, want the injected %q", sg.ThreadID, suggThread)
	}

	peerThread := PeerThread("dev-a", "dev-b")
	sh, err := Share([]registry.Recommendation{rec}, peerThread)
	if err != nil {
		t.Fatal(err)
	}
	if sh.ThreadID != peerThread {
		t.Errorf("Share thread = %q, want the injected %q", sh.ThreadID, peerThread)
	}
}

// TestChat005006_CoreIsIdentityFree is the arch/grep half of VAL-CHAT-005/006:
// core/msg imports no identity package, never derives self, and assigns From
// in NO code path (the DI layer stamps it).
func TestChat005006_CoreIsIdentityFree(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fromAssign := regexp.MustCompile(`\.From\s*=`)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(".", name))
		if err != nil {
			t.Fatal(err)
		}
		text := string(src)
		for _, forbidden := range []string{
			"tokenomics/internal/identity", "tokenomics/internal/enroll",
			"Identity.DevID", "OrgAdminThread",
		} {
			if strings.Contains(text, forbidden) {
				t.Errorf("%s references %q — core/msg must stay identity-free (VAL-CHAT-005)", name, forbidden)
			}
		}
		if loc := fromAssign.FindString(text); loc != "" {
			t.Errorf("%s assigns Message.From — only the DI layer sets From (VAL-CHAT-006)", name)
		}
	}
}

// TestChat006_FromSetByDILayerAndSelfFree: driving a send through the DI
// wiring shape (main.go's closure: Compose → stamp From=Identity.DevID() →
// Send), the seq==0 echo carries the injected dev_id and never counts toward
// Unread (VAL-CHAT-006, GRAFT-G2).
func TestChat006_FromSetByDILayerAndSelfFree(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	grantChat(t, s)

	// The DI layer's wiring (mirrors cmd/tokenomics main.go): it holds the
	// spine Identity and computes the thread + From; core only carries them.
	devID := "dev-42"
	sendMessage := func(threadID, kind string, sb SealedBody) error {
		m, err := Compose(DefaultSealer, kind, threadID, sb)
		if err != nil {
			return err
		}
		m.From = devID // Identity.DevID() — the DI layer's one stamp
		_, err = s.Send(m)
		return err
	}

	thread := AdminThread(devID)
	if err := sendMessage(thread, "chat", SealedBody{Text: "own echo"}); err != nil {
		t.Fatal(err)
	}
	out := s.Outbox()
	if len(out) != 1 || out[0].Seq != 0 {
		t.Fatalf("want one seq==0 echo, got %+v", out)
	}
	if out[0].From != devID {
		t.Fatalf("echo From = %q, want the injected dev_id %q", out[0].From, devID)
	}
	b, _ := s.Unread()
	if b.Total != 0 {
		t.Fatalf("own-sent echo counted toward Unread: %d", b.Total)
	}
}

// TestChat014_SingleChatScopeGatesAllThreeKindsAndPurgesAsUnit: one enumerated
// chat scope gates chat, feedback, AND suggestion sends (one trust
// relationship, one lifecycle), and revoking it purges bodies of all three
// kinds as a unit (VAL-CHAT-014, ADR-M13). Peer share is deliberately NOT
// covered (T5's own consent surface — the scope stays minimal).
func TestChat014_SingleChatScopeGatesAllThreeKindsAndPurgesAsUnit(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	thread := AdminThread("dev-a")
	rec := chatAuthoredRec(t, "Batch Requests At Night")

	build := func(kind string) Message {
		t.Helper()
		var m Message
		var err error
		switch kind {
		case "chat":
			m, err = Chat("hello", thread)
		case "feedback":
			m, err = Feedback(3, "fine", "", thread)
		case "suggestion":
			m, err = Suggestion(rec, "")
		}
		if err != nil {
			t.Fatal(err)
		}
		return m
	}

	// Default OFF: every gated kind refuses with the opt-in signal.
	for _, kind := range []string{"chat", "feedback", "suggestion"} {
		if _, err := s.Send(build(kind)); err != ErrConsentRequired {
			t.Fatalf("%s send before grant: err=%v, want ErrConsentRequired", kind, err)
		}
	}
	// Peer share is not gated by the chat scope (enumerated & minimal).
	if _, err := s.Send(mustShare(t, rec)); err != nil {
		t.Fatalf("peer share must not be gated by the chat scope: %v", err)
	}

	// One grant enables all three.
	grantChat(t, s)
	for _, kind := range []string{"chat", "feedback", "suggestion"} {
		if _, err := s.Send(build(kind)); err != nil {
			t.Fatalf("%s send after grant: %v", kind, err)
		}
	}

	// One revoke blocks all three — at Send AND at the raw Enqueue layer.
	if err := s.SetChatConsent(false); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"chat", "feedback", "suggestion"} {
		if _, err := s.Send(build(kind)); err != ErrMessagingDisabled {
			t.Fatalf("%s send after revoke: err=%v, want ErrMessagingDisabled", kind, err)
		}
		if _, err := s.Enqueue(build(kind)); err != ErrMessagingDisabled {
			t.Fatalf("%s raw Enqueue after revoke: err=%v, want ErrMessagingDisabled", kind, err)
		}
	}

	// One purge erases the bodies of all three kinds as a unit.
	receipt, err := s.Purge(PurgeChat)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.DeletedLocal < 3 {
		t.Fatalf("purge deleted %d records, want the 3 gated-kind bodies (+share)", receipt.DeletedLocal)
	}
	threads, _ := s.Threads()
	if len(threads) != 0 {
		t.Fatalf("threads survive the unit purge: %+v", threads)
	}
	if got := s.Inbox(thread); len(got) != 0 {
		t.Fatalf("bodies survive the unit purge: %+v", got)
	}
}

// mustShare builds a valid peer share message.
func mustShare(t *testing.T, rec registry.Recommendation) Message {
	t.Helper()
	m, err := Share([]registry.Recommendation{rec}, PeerThread("dev-a", "dev-b"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// mustJSON marshals or fails the test.
func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
