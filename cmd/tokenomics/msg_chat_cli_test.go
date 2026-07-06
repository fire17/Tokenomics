package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/core/msg"
)

// VAL-CHAT-018 evidence (in-process half; the real-binary transcript rides the
// pty-tagged chat PTY test): `msg send` and `msg read` are JSON-only,
// non-interactive, consent-gated, exit 0/1/2, and print no secret values.
// captureRun drives run() against pipe-backed (non-TTY) stdio — the msg verbs
// return before any TUI code path can start.

// TestMsgSendRead_JSONNonInteractive walks the full headless flow: consent
// default-OFF refusal → grant → send chat + feedback → an ingested reply →
// read advances the cursor — asserting JSON stdout and exit codes throughout.
func TestMsgSendRead_JSONNonInteractive(t *testing.T) {
	hermeticHome(t)
	thread := "admin:dev-cli"

	// 1) Consent defaults OFF: send refuses with exit 1, no prompt, no record.
	code, out, errOut := captureRun(t, "msg", "send", "--thread", thread, "--kind", "chat", "--text", "hello admin")
	if code != 1 {
		t.Fatalf("pre-consent send: exit %d (stdout=%s), want 1", code, out)
	}
	if !strings.Contains(errOut, "opt-in") {
		t.Errorf("pre-consent send stderr should carry the opt-in reason, got: %s", errOut)
	}

	// 2) Grant the scope (the headless opt-in gesture).
	code, out, _ = captureRun(t, "msg", "consent", "grant")
	if code != 0 {
		t.Fatalf("consent grant: exit %d", code)
	}
	var consent struct {
		Granted *bool `json:"granted"`
	}
	if err := json.Unmarshal([]byte(out), &consent); err != nil || consent.Granted == nil || !*consent.Granted {
		t.Fatalf("consent grant JSON wrong (err=%v): %s", err, out)
	}

	// 3) Send a chat and a rec-scoped feedback; both land as seq==0 outbox JSON.
	code, out, errOut = captureRun(t, "msg", "send", "--thread", thread, "--kind", "chat", "--text", "please enable compaction", "--from", "dev-cli")
	if code != 0 {
		t.Fatalf("chat send: exit %d, stderr=%s", code, errOut)
	}
	var sent msgSendPayload
	if err := json.Unmarshal([]byte(out), &sent); err != nil {
		t.Fatalf("send stdout is not valid JSON: %v\n%s", err, out)
	}
	if sent.Sent.Seq != 0 || sent.Sent.ThreadID != thread || sent.Sent.From != "dev-cli" || sent.QueueDepth != 1 {
		t.Fatalf("send payload wrong: %+v", sent)
	}

	code, out, errOut = captureRun(t, "msg", "send", "--thread", thread, "--kind", "feedback",
		"--rating", "4", "--experience", "compaction saved us real money", "--rec-scope", "auto-compaction", "--from", "dev-cli")
	if code != 0 {
		t.Fatalf("feedback send: exit %d, stderr=%s", code, errOut)
	}
	if err := json.Unmarshal([]byte(out), &sent); err != nil {
		t.Fatalf("feedback stdout is not valid JSON: %v\n%s", err, out)
	}
	if sent.Sent.Kind != "feedback" || sent.Sent.Rating == nil || *sent.Sent.Rating != 4 || sent.QueueDepth != 2 {
		t.Fatalf("feedback payload wrong: %+v", sent)
	}

	// 4) A bad rating is refused at the gate (exit 1, nothing enqueued).
	code, _, _ = captureRun(t, "msg", "send", "--thread", thread, "--kind", "feedback", "--rating", "7", "--experience", "x")
	if code != 1 {
		t.Fatalf("bad-rating send: exit %d, want 1 (CHAT-003 cheap-gate)", code)
	}

	// 5) Ingest an admin reply (seq 1), then `msg read` advances the cursor.
	store, err := msg.OpenStore(msg.StoreName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Ingest([]msg.Message{{
		SchemaVersion: msg.CurrentSchemaVersion, Seq: 1, ThreadID: thread, From: "admin",
		At: time.Now().UTC(), Kind: "chat", EnvelopeV: "1",
		Body: []byte(`{"text":"rolled out"}`), ClientUUID: "cli-reply-1",
	}}); err != nil {
		t.Fatal(err)
	}

	code, out, errOut = captureRun(t, "msg", "read", "--thread", thread)
	if code != 0 {
		t.Fatalf("read: exit %d, stderr=%s", code, errOut)
	}
	var read msgReadPayload
	if err := json.Unmarshal([]byte(out), &read); err != nil {
		t.Fatalf("read stdout is not valid JSON: %v\n%s", err, out)
	}
	if read.ReadUpTo != 1 || read.Badge.PerThread[thread] != 0 {
		t.Fatalf("read did not advance the cursor / clear unread: %+v", read)
	}

	// 6) Explicit --upto and idempotence (the cursor never rewinds).
	code, out, _ = captureRun(t, "msg", "read", "--thread", thread, "--upto", "1")
	if code != 0 {
		t.Fatalf("re-read: exit %d", code)
	}
	if err := json.Unmarshal([]byte(out), &read); err != nil || read.ReadUpTo != 1 {
		t.Fatalf("re-read payload wrong (err=%v): %s", err, out)
	}

	// 7) Usage errors exit 2.
	if code, _, _ = captureRun(t, "msg", "send", "--kind", "chat", "--text", "x"); code != 2 {
		t.Fatalf("send without --thread: exit %d, want 2", code)
	}
	if code, _, _ = captureRun(t, "msg", "read"); code != 2 {
		t.Fatalf("read without --thread: exit %d, want 2", code)
	}
	if code, _, _ = captureRun(t, "msg", "consent", "bogus"); code != 2 {
		t.Fatalf("consent bogus: exit %d, want 2", code)
	}
}

// TestMsgConsentRevoke_PurgesAndBlocks: `msg consent revoke` runs the DESIGN 10
// sequence (scope flip + two-phase purge) — after it, sends are blocked and the
// receipt shows local-done with the server phase honestly pending (CHAT-015).
func TestMsgConsentRevoke_PurgesAndBlocks(t *testing.T) {
	hermeticHome(t)
	thread := "admin:dev-cli"

	if code, _, _ := captureRun(t, "msg", "consent", "grant"); code != 0 {
		t.Fatal("grant failed")
	}
	if code, _, _ := captureRun(t, "msg", "send", "--thread", thread, "--kind", "chat", "--text", "to be purged"); code != 0 {
		t.Fatal("seed send failed")
	}

	code, out, _ := captureRun(t, "msg", "consent", "revoke")
	if code != 0 {
		t.Fatalf("revoke: exit %d", code)
	}
	var st msgConsentPayload
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("revoke stdout is not valid JSON: %v\n%s", err, out)
	}
	if st.Granted == nil || *st.Granted {
		t.Fatalf("revoke did not flip the scope: %s", out)
	}
	if st.Purge == nil || st.Purge.LocalDoneAt.IsZero() || st.Purge.ServerAcked || st.Purge.CompletedAt != nil {
		t.Fatalf("two-phase receipt wrong after offline revoke (CHAT-015): %s", out)
	}
	if st.PurgeIntent != string(msg.PurgeChat) {
		t.Fatalf("durable purge intent missing (CHAT-016): %s", out)
	}

	// New sends are blocked with the honest disabled reason.
	code, _, errOut := captureRun(t, "msg", "send", "--thread", thread, "--kind", "chat", "--text", "after revoke")
	if code != 1 || !strings.Contains(errOut, "disabled") {
		t.Fatalf("post-revoke send: exit %d stderr=%s, want 1 + disabled", code, errOut)
	}
}

// TestMsgChatVerbs_NoSecretValues: the send/read/consent transcripts never
// carry key material or credential-shaped values (the safety invariant every
// headless surface obeys; the store holds no secrets by design, so this guards
// the OUTPUT shape against future regressions).
func TestMsgChatVerbs_NoSecretValues(t *testing.T) {
	hermeticHome(t)
	thread := "admin:dev-cli"
	captureRun(t, "msg", "consent", "grant")
	captureRun(t, "msg", "send", "--thread", thread, "--kind", "chat", "--text", "clean transcript")

	for _, args := range [][]string{
		{"msg", "send", "--thread", thread, "--kind", "chat", "--text", "x2"},
		{"msg", "read", "--thread", thread},
		{"msg", "consent", "status"},
	} {
		_, out, errOut := captureRun(t, args...)
		for _, needle := range []string{"sk-ant-", "OPENAI_API_KEY", "BEGIN PRIVATE KEY", "BEGIN EC PRIVATE KEY", "Bearer "} {
			if strings.Contains(out, needle) || strings.Contains(errOut, needle) {
				t.Errorf("%v transcript leaks %q", args, needle)
			}
		}
	}
}
