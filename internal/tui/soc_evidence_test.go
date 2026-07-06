package tui

import (
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/snapshot"
)

// VAL-SOC-002: the chat surface binds T4's existing RunOptions closures
// (SendMessage/LoadThread/MarkRead/LoadBadge); T5 defines NO parallel
// ChatThreads/ChatHistory/ChatSend/ChatSubscribe closures (ADR-T5-15, P12).
func TestSOC002_ChatBindsSharedClosures_NoParallelChatClosures(t *testing.T) {
	rt := reflect.TypeOf(RunOptions{})
	for _, f := range []string{"SendMessage", "LoadThread", "MarkRead", "LoadBadge"} {
		if _, ok := rt.FieldByName(f); !ok {
			t.Fatalf("RunOptions must carry the shared closure %q the chat surface binds", f)
		}
	}
	for _, f := range []string{"ChatThreads", "ChatHistory", "ChatSend", "ChatSubscribe"} {
		if _, ok := rt.FieldByName(f); ok {
			t.Fatalf("forbidden parallel closure %q present on RunOptions (P12 no duplication)", f)
		}
	}
}

// VAL-SOC-007: social badge counts flow through the injected SocialCounts()
// closure — NO SocialSummary field is added to snapshot.Snapshot; its
// SchemaVersion stays "1" (layering law, VAL-ARCH-002).
func TestSOC007_SocialCountsClosure_NoSnapshotField(t *testing.T) {
	rt := reflect.TypeOf(RunOptions{})
	if _, ok := rt.FieldByName("SocialCounts"); !ok {
		t.Fatal("RunOptions must carry the SocialCounts closure (the ONLY social wiring seam)")
	}

	st := reflect.TypeOf(snapshot.Snapshot{})
	for i := 0; i < st.NumField(); i++ {
		if strings.Contains(strings.ToLower(st.Field(i).Name), "social") {
			t.Fatalf("snapshot.Snapshot must carry NO social field, found %q", st.Field(i).Name)
		}
	}
	if snapshot.SchemaVersion != "1" {
		t.Fatalf("snapshot.SchemaVersion must stay \"1\", got %q", snapshot.SchemaVersion)
	}
}

// VAL-SOC-004: the chat message log is ordered by server Seq (int64), never by
// wall-clock At, so display is clock-skew safe (P15).
func TestSOC004_ChatLogOrderedBySeqNotAt(t *testing.T) {
	base := time.Now()
	// Out-of-order At, monotonic Seq: Seq 1 carries the LATEST At, Seq 3 the
	// earliest — sorting by At would invert the true send order.
	in := []msg.Message{
		{Seq: 2, At: base.Add(5 * time.Minute)},
		{Seq: 3, At: base.Add(1 * time.Minute)},
		{Seq: 1, At: base.Add(9 * time.Minute)},
	}
	out := sortMsgsBySeq(in)
	if out[0].Seq != 1 || out[1].Seq != 2 || out[2].Seq != 3 {
		t.Fatalf("must render in Seq order regardless of At skew, got %d,%d,%d", out[0].Seq, out[1].Seq, out[2].Seq)
	}

	// Unsent local echoes (Seq==0, awaiting server ack) sort AFTER every acked
	// message, never interleaved by their provisional At.
	in2 := []msg.Message{
		{Seq: 0, At: base.Add(2 * time.Hour)},
		{Seq: 5, At: base},
	}
	out2 := sortMsgsBySeq(in2)
	if out2[0].Seq != 5 || out2[1].Seq != 0 {
		t.Fatalf("unsent (Seq 0) must sort after acked, got %d,%d", out2[0].Seq, out2[1].Seq)
	}
}

// VAL-SOC-005: T5 spawns zero resident goroutines/timers of its own — opening
// and closing the chat compose view leaks nothing (P24, P4; resident cost = 0).
// The chat surface has NO subscribe channel: the view is driven by tea.Cmd
// goroutines that die naturally, so a full open/close cycle nets no goroutine.
func TestSOC005_ChatViewLeaksNoGoroutine(t *testing.T) {
	m, _ := newChatModel(t, "dev-t")
	thread := msg.AdminThread("dev-t")

	// Warm up once so any lazy one-time init isn't miscounted as a leak.
	if mm, _ := m.startMsgCompose("chat", thread); mm != nil {
		_, _ = mm.(Model).updateMsgCompose(tea.KeyPressMsg{Code: tea.KeyEscape})
	}
	runtime.GC()
	before := runtime.NumGoroutine()

	for i := 0; i < 25; i++ {
		mm, _ := m.startMsgCompose("chat", thread)
		opened := mm.(Model)
		// Close the compose view (esc) — a subscribe channel, if any existed,
		// would be cancelled here.
		_, _ = opened.updateMsgCompose(tea.KeyPressMsg{Code: tea.KeyEscape})
	}

	runtime.GC()
	after := runtime.NumGoroutine()
	if after > before {
		t.Fatalf("chat open/close leaked goroutines: before=%d after=%d (T5 resident cost must be 0)", before, after)
	}
}
