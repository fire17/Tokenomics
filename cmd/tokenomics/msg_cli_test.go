package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/core/msg"
)

// seedMsgStore populates the hermetic config dir with a small message store:
// two ingested inbound messages (one of an unknown kind) and one enqueued
// outbox record, so every health metric has a defined value.
func seedMsgStore(t *testing.T) {
	t.Helper()
	s, err := msg.OpenStore(msg.StoreName)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(msg.SealedBody{Text: "hello dev"})
	now := time.Now().UTC()
	inbound := []msg.Message{
		{
			SchemaVersion: msg.CurrentSchemaVersion, Seq: 1, ThreadID: msg.AdminThread("dev1"),
			From: "admin", At: now, Kind: "chat", EnvelopeV: "1", Body: body, ClientUUID: "uuid-cli-1",
		},
		{
			SchemaVersion: msg.CurrentSchemaVersion, Seq: 2, ThreadID: msg.AdminThread("dev1"),
			From: "admin", At: now, Kind: "future-kind", EnvelopeV: "1", Body: body, ClientUUID: "uuid-cli-2",
		},
	}
	if applied, err := s.Ingest(inbound); err != nil || applied != 2 {
		t.Fatalf("seed ingest: applied=%d err=%v", applied, err)
	}
	if _, err := s.Enqueue(msg.Message{
		ThreadID: msg.AdminThread("dev1"), Kind: "chat", EnvelopeV: "1", Body: body, ClientUUID: "uuid-cli-out",
	}); err != nil {
		t.Fatalf("seed enqueue: %v", err)
	}
}

// VAL-MSG-020: `tokenomics msg inbox --json` emits the health block with
// every named counter/gauge, sampled off the hot path.
func TestMsgInbox_JSONHealthBlock(t *testing.T) {
	hermeticHome(t)
	seedMsgStore(t)

	code, out, errOut := captureRun(t, "msg", "inbox", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr=%s", code, errOut)
	}

	var payload struct {
		SchemaVersion string                     `json:"schema_version"`
		Threads       []map[string]any           `json:"threads"`
		Badge         map[string]any             `json:"badge"`
		Health        map[string]json.RawMessage `json:"health"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, out)
	}
	if payload.SchemaVersion != msg.CurrentSchemaVersion {
		t.Errorf("schema_version = %q", payload.SchemaVersion)
	}
	if len(payload.Threads) != 1 {
		t.Errorf("threads = %d, want 1", len(payload.Threads))
	}

	// Every named metric of the contract must be present in the health block.
	for _, metric := range []string{
		"msg_enqueue_total", "msg_ingest_total", "msg_dedupe_hit_total",
		"msg_unknown_kind_total", "msg_compaction_total",
		"msg_queue_depth", "msg_unread_total", "msg_sync_age_s",
	} {
		if _, ok := payload.Health[metric]; !ok {
			t.Errorf("health block missing %s", metric)
		}
	}
	// And the seeded store gives them defined, non-trivial values.
	assertHealthValue(t, payload.Health, "msg_enqueue_total", 1)
	assertHealthValue(t, payload.Health, "msg_ingest_total", 2)
	assertHealthValue(t, payload.Health, "msg_unknown_kind_total", 1)
	assertHealthValue(t, payload.Health, "msg_queue_depth", 1)
	assertHealthValue(t, payload.Health, "msg_unread_total", 2)
	var syncAge float64
	if err := json.Unmarshal(payload.Health["msg_sync_age_s"], &syncAge); err != nil || syncAge < 0 {
		t.Errorf("msg_sync_age_s = %v (err %v), want ≥ 0 after a sync", syncAge, err)
	}
}

// A fresh (never-synced, empty) store still emits the full health block, with
// msg_sync_age_s = -1.
func TestMsgInbox_JSONEmptyStore(t *testing.T) {
	hermeticHome(t)
	code, out, errOut := captureRun(t, "msg", "inbox", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr=%s", code, errOut)
	}
	var payload struct {
		Health map[string]float64 `json:"health"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, out)
	}
	if got := payload.Health["msg_sync_age_s"]; got != -1 {
		t.Errorf("msg_sync_age_s = %v on a never-synced store, want -1", got)
	}
}

// Usage errors: bare `msg` and unknown verbs exit 2 without touching stdout.
func TestMsg_UsageErrors(t *testing.T) {
	hermeticHome(t)
	for _, args := range [][]string{{"msg"}, {"msg", "bogus"}} {
		code, out, errOut := captureRun(t, args...)
		if code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
		if out != "" {
			t.Errorf("%v: unexpected stdout %q", args, out)
		}
		if !strings.Contains(errOut, "msg inbox") {
			t.Errorf("%v: usage text missing from stderr: %s", args, errOut)
		}
	}
}

func assertHealthValue(t *testing.T, health map[string]json.RawMessage, metric string, want float64) {
	t.Helper()
	var got float64
	if err := json.Unmarshal(health[metric], &got); err != nil {
		t.Errorf("%s: %v", metric, err)
		return
	}
	if got != want {
		t.Errorf("%s = %v, want %v", metric, got, want)
	}
}
