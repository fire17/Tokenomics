package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tokenomics/internal/core/msg"
)

// Real-surface evidence for the dev↔dev social CLI (VAL-SOC-001/003): drive the
// top-level run() dispatcher through `msg chat` / `msg friends` under a hermetic
// HOME, asserting JSON stdout, exit codes, the peer:<a>+<b> thread routing, and
// zero-outbound on every refusal. The friend-edge mirror is seeded on disk (the
// last-synced offline projection) since spine is out of scope here.

// writeFriendMirror seeds a local friend-edge mirror file and returns its path.
func writeFriendMirror(t *testing.T, edges string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "friends.json")
	if err := os.WriteFile(p, []byte(edges), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestMsgChat_PeerThreadAndRefusals is the VAL-SOC-001/003 transcript: a chat to
// an accepted friend enqueues kind:"chat" on the peer:<a>+<b> thread (exit 0),
// and a chat to a stranger, to self, or to a blocked peer refuses (exit 1) with
// an explicit reason and NO outbound emitted (the outbox never grows).
func TestMsgChat_PeerThreadAndRefusals(t *testing.T) {
	hermeticHome(t)
	mir := writeFriendMirror(t, `[{"peer":"dev_b","state":"accepted"},{"peer":"dev_c","state":"blocked"}]`)
	store := "soc_chat_test.ndjson"

	// Chat rides the opt-in chat scope — grant it first (the headless gesture).
	if code, _, errOut := captureRun(t, "msg", "consent", "grant", "--store", store); code != 0 {
		t.Fatalf("consent grant: exit %d, stderr=%s", code, errOut)
	}

	// VAL-SOC-001: chat to the accepted friend dev_b.
	code, out, errOut := captureRun(t, "msg", "chat", "dev_b", "--text", "hi from a",
		"--from", "dev_a", "--friends", mir, "--store", store)
	if code != 0 {
		t.Fatalf("chat to friend: exit %d, stderr=%s", code, errOut)
	}
	var sent msgSendPayload
	if err := json.Unmarshal([]byte(out), &sent); err != nil {
		t.Fatalf("chat stdout is not valid JSON: %v\n%s", err, out)
	}
	if sent.Sent.Kind != "chat" {
		t.Errorf("want Kind chat, got %q", sent.Sent.Kind)
	}
	if want := msg.PeerThread("dev_a", "dev_b"); sent.Sent.ThreadID != want {
		t.Errorf("want ThreadID %q, got %q", want, sent.Sent.ThreadID)
	}
	if sent.QueueDepth != 1 {
		t.Errorf("want queue depth 1 after one chat, got %d", sent.QueueDepth)
	}
	// The text is carried in the sealed body (base64 of the SealedBody JSON).
	var sb msg.SealedBody
	if err := json.Unmarshal(sent.Sent.Body, &sb); err != nil || sb.Text != "hi from a" {
		t.Fatalf("chat body must carry the text (err=%v): %q", err, string(sent.Sent.Body))
	}

	// VAL-SOC-003: stranger / self / blocked each refuse with exit 1 + a reason,
	// and NEVER grow the outbox (still depth 1 — the one accepted-friend chat).
	for _, tc := range []struct {
		name, peer, wantSubstr string
	}{
		{"stranger", "dev_stranger", "not an accepted friend"},
		{"self", "dev_a", "cannot address self"},
		{"blocked", "dev_c", "blocked"},
	} {
		code, out, errOut := captureRun(t, "msg", "chat", tc.peer, "--text", "hi",
			"--from", "dev_a", "--friends", mir, "--store", store)
		if code != 1 {
			t.Errorf("%s: exit %d (stdout=%s), want 1", tc.name, code, out)
		}
		if !strings.Contains(errOut, tc.wantSubstr) {
			t.Errorf("%s: stderr should explain %q, got: %s", tc.name, tc.wantSubstr, errOut)
		}
		if strings.TrimSpace(out) != "" {
			t.Errorf("%s: a refused chat must emit no stdout record, got: %s", tc.name, out)
		}
	}

	// Zero-outbound proof: after all refusals the outbox still holds exactly the
	// one accepted-friend chat (a re-send to dev_b lands at depth 2, not more).
	code, out, errOut = captureRun(t, "msg", "chat", "dev_b", "--text", "again",
		"--from", "dev_a", "--friends", mir, "--store", store)
	if code != 0 {
		t.Fatalf("second chat to friend: exit %d, stderr=%s", code, errOut)
	}
	_ = json.Unmarshal([]byte(out), &sent)
	if sent.QueueDepth != 2 {
		t.Fatalf("outbox must be 2 (the two dev_b chats only — refusals added nothing), got %d", sent.QueueDepth)
	}
}

// TestMsgChat_UsageErrors: a missing friend or missing --text is a usage error
// (exit 2), distinct from a refusal (exit 1).
func TestMsgChat_UsageErrors(t *testing.T) {
	hermeticHome(t)
	if code, _, _ := captureRun(t, "msg", "chat", "--text", "hi"); code != 2 {
		t.Errorf("missing <friend>: want exit 2, got %d", code)
	}
	if code, _, _ := captureRun(t, "msg", "chat", "dev_b"); code != 2 {
		t.Errorf("missing --text: want exit 2, got %d", code)
	}
}

// TestMsgFriends_EmitsControlFrame: `msg friends request <peer>` emits exactly
// one kind:"friend-msg" control frame on the peer thread (exit 0); an unknown
// action is a usage error (exit 2).
func TestMsgFriends_EmitsControlFrame(t *testing.T) {
	hermeticHome(t)
	store := "soc_friends_test.ndjson"

	code, out, errOut := captureRun(t, "msg", "friends", "request", "dev_b", "--from", "dev_a", "--store", store)
	if code != 0 {
		t.Fatalf("friends request: exit %d, stderr=%s", code, errOut)
	}
	var p friendsPayload
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatalf("friends stdout is not valid JSON: %v\n%s", err, out)
	}
	if p.Action != "request" || p.Peer != "dev_b" {
		t.Errorf("friends payload wrong: %+v", p)
	}
	if p.Emitted.Kind != "friend-msg" {
		t.Errorf("want emitted Kind friend-msg, got %q", p.Emitted.Kind)
	}
	if want := msg.PeerThread("dev_a", "dev_b"); p.Emitted.ThreadID != want {
		t.Errorf("want thread %q, got %q", want, p.Emitted.ThreadID)
	}
	if p.QueueDepth != 1 {
		t.Errorf("want queue depth 1, got %d", p.QueueDepth)
	}

	if code, _, _ := captureRun(t, "msg", "friends", "frobnicate", "dev_b", "--store", store); code != 2 {
		t.Errorf("unknown action: want exit 2, got %d", code)
	}
}
