//go:build pty

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"tokenomics/internal/core/msg"
)

// W-MSG-NOTIFY real-surface evidence (tui-evidence skill: model tests PLUS a
// real PTY capture of the built binary): the unread badge appears/clears on
// the dashboard, 'M' opens the notification center while 'm' still opens the
// recs menu, entering a thread clears its unread through the real store,
// --resume-view=messages reopens the inbox re-seeded from disk
// (VAL-NOTIFY-006/007/011/013), and `msg inbox --json` is the headless view
// of the same store (VAL-NOTIFY-014).

// seedMsgFixtures builds an isolated HOME/XDG pair with a returning-user
// profile and a message store holding three threads (3 unread total: admin 2,
// peer 1, suggestion 0), written through the REAL msg package so the on-disk
// format is exactly what the binary reads.
func seedMsgFixtures(t *testing.T) (env []string) {
	t.Helper()
	home := t.TempDir()
	xdg := t.TempDir()
	cfgDir := filepath.Join(xdg, "tokenomics")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "profile.json"), []byte(`{"schema_version":"1","first_run_card_seen":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Seed through the real package under the same XDG the binary will get.
	t.Setenv("XDG_CONFIG_HOME", xdg)
	s, err := msg.OpenStore(msg.StoreName)
	if err != nil {
		t.Fatal(err)
	}
	body := func(text string) []byte {
		b, _ := json.Marshal(msg.SealedBody{Text: text})
		return b
	}
	now := time.Now().UTC()
	mk := func(thread string, seq int64, at time.Time, text string) msg.Message {
		return msg.Message{
			SchemaVersion: msg.CurrentSchemaVersion, Seq: seq, ThreadID: thread,
			From: "admin", At: at, Kind: "chat", EnvelopeV: "1",
			Body: body(text), ClientUUID: thread + "-" + text,
		}
	}
	admin := msg.AdminThread("dev1")
	peer := msg.PeerThread("a", "b")
	sugg := "suggestion:zip"
	if _, err := s.Ingest([]msg.Message{
		mk(admin, 5, now.Add(-3*time.Hour), "read one"),
		mk(admin, 6, now.Add(-2*time.Hour), "reply six"),
		mk(admin, 7, now.Add(-1*time.Hour), "reply seven"),
		mk(sugg, 1, now.Add(-26*time.Hour), "old suggestion"),
		mk(peer, 1, now.Add(-30*time.Minute), "read peer"),
		mk(peer, 2, now.Add(-10*time.Minute), "fresh share"),
	}); err != nil {
		t.Fatal(err)
	}
	// Read cursors: admin read up to 5 (unread 2: seq 6,7); peer up to 1
	// (unread 1: seq 2); suggestion fully read (unread 0).
	for thread, upto := range map[string]int64{admin: 5, peer: 1, sugg: 1} {
		if err := s.MarkRead(thread, upto); err != nil {
			t.Fatal(err)
		}
	}
	b, err := s.Unread()
	if err != nil || b.Total != 3 {
		t.Fatalf("fixture badge = %+v (err %v), want total 3", b, err)
	}
	return ptyEnv(home, xdg)
}

// VAL-NOTIFY-006/007/013 (real surface): the badge renders pre-seeded on the
// dashboard, M opens the center (m still opens recs), entering a thread
// clears its unread through the real store and the badge drops 3 → 2.
func TestPTY_MessagesBadgeCenterAndReadClears(t *testing.T) {
	bin := buildBinary(t)
	env := seedMsgFixtures(t)

	// Flow 1: badge appears → M opens the center → enter the newest thread →
	// MarkRead hits the real store → the badge drops 3 → 2. Every waitFor
	// target appears exactly once, so the cumulative capture is unambiguous.
	out := drivePTY(t, bin, env, 120, 40, []ptyStep{
		// Badge glyph appears on the dashboard with the store-seeded count.
		{waitFor: "✉ ● 3", send: ""},
		// M opens the notification center: threads + counts + last-synced line.
		{waitFor: "", send: "M"},
		{waitFor: "Messages", send: ""},
		{waitFor: "peer:a+b", send: ""},
		{waitFor: "2 unread", send: ""},
		{waitFor: "last synced", send: ""},
		// Enter the newest thread (peer:a+b, 1 unread) — MarkRead runs against
		// the real store, and the badge drops to 2 in the thread-view footer.
		{waitFor: "", send: "\r"},
		{waitFor: "Thread peer:a+b", send: ""},
		{waitFor: "✉ ● 2", send: ""},
		{waitFor: "", send: "q"},
	})

	plainOut := ansi.Strip(out)
	for _, want := range []string{"✉ ● 3", "Messages", "2 unread", "last synced", "Thread peer:a+b", "✉ ● 2"} {
		if !strings.Contains(plainOut, want) {
			t.Errorf("PTY capture missing %q", want)
		}
	}
	// The stale-sync line is a NORMAL state: no error wording anywhere.
	for _, bad := range []string{"sync error", "sync failed", "ERROR"} {
		if strings.Contains(plainOut, bad) {
			t.Errorf("PTY capture contains error wording %q for a normal stale-sync state", bad)
		}
	}

	// Flow 2 (fresh run — VAL-NOTIFY-006 regression): lowercase m still opens
	// the recs menu, and M opens the center, with no collision.
	out2 := drivePTY(t, bin, env, 120, 40, []ptyStep{
		{waitFor: "diagnose and optimize your AI-harness", send: ""},
		{waitFor: "", send: "m"},
		{waitFor: "Recommendations — biggest savings", send: ""},
		// 'b' backs out to the dashboard (a lone ESC glued to the next byte
		// would parse as an alt-chord in the terminal stream).
		{waitFor: "", send: "b"},
		{waitFor: "", send: "M"},
		{waitFor: "Messages", send: ""},
		{waitFor: "", send: "q"},
	})
	plain2 := ansi.Strip(out2)
	iMenu := strings.Index(plain2, "Recommendations — biggest savings")
	iMsgs := strings.Index(plain2, "Messages")
	if iMenu < 0 || iMsgs < 0 || iMsgs < iMenu {
		t.Errorf("flow 2 should show the recs menu (m) THEN the messages center (M); indices menu=%d messages=%d", iMenu, iMsgs)
	}
}

// VAL-NOTIFY-007 (clear state): with no message store, no badge glyph renders.
func TestPTY_NoStoreNoBadge(t *testing.T) {
	bin := buildBinary(t)
	out := runPTY(t, bin) // isolated empty HOME/XDG (helper seeds only a profile)
	if strings.Contains(ansi.Strip(out), "✉") {
		t.Errorf("empty store must render NO unread badge, got:\n%s", ansi.Strip(out))
	}
}

// VAL-NOTIFY-011 (real surface): the re-exec argv form --resume-view=messages
// reopens the notification center populated from the store — unread survives
// because it lives in the store, not the Model. (viewKey/viewFromKey
// round-trip is pinned in internal/tui TestMessages_ResumeViewRoundTrip.)
func TestPTY_MessagesResumeView(t *testing.T) {
	bin := buildBinary(t)
	env := seedMsgFixtures(t)

	out := drivePTY(t, bin, env, 120, 40, []ptyStep{
		{waitFor: "Messages", send: ""}, // reopened straight into the inbox
		{waitFor: "✉ ● 3", send: ""},    // badge re-seeded from disk
		{waitFor: "2 unread", send: ""}, // per-thread counts re-seeded
		{waitFor: "peer:a+b", send: ""}, // thread list re-seeded
		{waitFor: "", send: "q"},
	}, "--resume-view=messages")

	if !strings.Contains(ansi.Strip(out), "last synced") {
		t.Errorf("resumed inbox should render the last-synced line, got:\n%s", ansi.Strip(out))
	}
}

// VAL-NOTIFY-014 (real surface): the real binary's `msg inbox --json` exposes
// per-thread unread, the total, and last_synced — read from the store, never
// the snapshot (ADR-M9).
func TestPTY_MsgInboxJSON(t *testing.T) {
	bin := buildBinary(t)
	env := seedMsgFixtures(t)

	out := runHeadless(t, bin, env, 0, "msg", "inbox", "--json")
	start := strings.Index(out, "{")
	if start < 0 {
		t.Fatalf("no JSON in output:\n%s", out)
	}
	var payload struct {
		Threads []struct {
			ID     string `json:"id"`
			Unread int    `json:"unread"`
		} `json:"threads"`
		Badge struct {
			Total        int            `json:"total"`
			PerThread    map[string]int `json:"per_thread"`
			LastSyncedAt time.Time      `json:"last_synced_at"`
		} `json:"badge"`
		Health map[string]any `json:"health"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out[start:])), &payload); err != nil {
		t.Fatalf("parse msg inbox --json: %v\n%s", err, out)
	}
	perThread := map[string]int{}
	for _, th := range payload.Threads {
		perThread[th.ID] = th.Unread
	}
	if perThread[msg.AdminThread("dev1")] != 2 || perThread[msg.PeerThread("a", "b")] != 1 || perThread["suggestion:zip"] != 0 {
		t.Errorf("per-thread unread wrong: %+v", perThread)
	}
	if payload.Badge.Total != 3 {
		t.Errorf("badge.total = %d, want 3", payload.Badge.Total)
	}
	if payload.Badge.LastSyncedAt.IsZero() {
		t.Error("badge.last_synced_at must be sourced from the store (nonzero after ingest)")
	}
	if got, ok := payload.Health["msg_unread_total"].(float64); !ok || int(got) != 3 {
		t.Errorf("health.msg_unread_total = %v, want 3", payload.Health["msg_unread_total"])
	}
	if _, ok := payload.Health["msg_badge_recompute_ms"]; !ok {
		t.Error("health must carry the lazily-sampled msg_badge_recompute_ms gauge")
	}
}
