package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"tokenomics/internal/core/msg"
)

// wireRecorder records what the shipped buildSyncInbox closure actually puts on
// the wire: outbox pushes and consent (purge) revokes. It stands in for the
// spine so the REAL msgTransport + the REAL DI wiring in buildSyncInbox are
// exercised end to end — not a re-implementation (VAL-MSG-WIRE-001 requires the
// shipped cmd/tokenomics DI path, not core/msg alone).
type wireRecorder struct {
	mu     sync.Mutex
	pushes int
	purges []string // consent revoke scopes seen
	srv    *httptest.Server
}

func newWireRecorder(t *testing.T) *wireRecorder {
	t.Helper()
	w := &wireRecorder{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/outbox", func(rw http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		w.pushes++
		w.mu.Unlock()
		_ = json.NewEncoder(rw).Encode(map[string]any{"seq": 1})
	})
	mux.HandleFunc("GET /v1/inbox", func(rw http.ResponseWriter, r *http.Request) {
		rw.WriteHeader(http.StatusNotModified) // no inbound; keep the tick clean
	})
	mux.HandleFunc("POST /v1/consent", func(rw http.ResponseWriter, r *http.Request) {
		var req struct{ Scope, Action string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.mu.Lock()
		if req.Action == "revoke" {
			w.purges = append(w.purges, req.Scope)
		}
		w.mu.Unlock()
		_ = json.NewEncoder(rw).Encode(map[string]any{"purge_completed_at": "2026-07-04T00:00:00Z"})
	})
	w.srv = httptest.NewServer(mux)
	t.Cleanup(w.srv.Close)
	return w
}

func (w *wireRecorder) counts() (pushes, purges int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.pushes, len(w.purges)
}

func (w *wireRecorder) transport() *msgTransport {
	return newMsgTransport(w.srv.Client(), w.srv.URL, "dev-a")
}

func queuedChat(t *testing.T, s *msg.Store, uuid string) {
	t.Helper()
	body, _ := json.Marshal(msg.SealedBody{Text: "hello admin"})
	if _, err := s.Enqueue(msg.Message{
		ThreadID: msg.AdminThread("dev-a"), Kind: "chat", EnvelopeV: "1", Body: body, ClientUUID: uuid,
	}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
}

// TestMsgWire_ConsentGateWrapsShippedSync proves the shipped buildSyncInbox
// closure wraps the transport in the chat-consent gate: a queued message is NOT
// pushed to the wire while chat consent is un-granted, and IS pushed once
// granted. Deleting the msg.GateTransport wrap in buildSyncInbox makes the
// un-consented push reach the wire → this test goes RED.
func TestMsgWire_ConsentGateWrapsShippedSync(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	rec := newWireRecorder(t)
	store, err := msg.OpenStore(msg.StoreName)
	if err != nil {
		t.Fatal(err)
	}
	sync := buildSyncInbox(store, rec.transport())

	// Consent never granted (default opt-in OFF): the gate must silence Push.
	queuedChat(t, store, "uuid-gate-1")
	if err := sync(); err != nil {
		t.Fatalf("sync (ungranted): %v", err)
	}
	if pushes, _ := rec.counts(); pushes != 0 {
		t.Fatalf("consent gate NOT wired: %d pushes reached the wire without consent (want 0)", pushes)
	}

	// Grant chat consent: the same queued record must now flush through.
	if err := store.SetChatConsent(true); err != nil {
		t.Fatal(err)
	}
	if err := sync(); err != nil {
		t.Fatalf("sync (granted): %v", err)
	}
	if pushes, _ := rec.counts(); pushes == 0 {
		t.Fatal("granted consent but nothing pushed — the gate is stuck closed")
	}
}

// TestMsgWire_PurgeIntentFlushedThroughShippedSync proves the shipped
// buildSyncInbox closure fires the durable purge intent every tick: a pending
// intent is signalled to the server (POST /v1/consent revoke) and cleared
// (MarkServerPurged) on ack. Deleting the msg.FirePurgeIntent call in
// buildSyncInbox leaves the intent un-flushed → this test goes RED.
func TestMsgWire_PurgeIntentFlushedThroughShippedSync(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	rec := newWireRecorder(t)
	store, err := msg.OpenStore(msg.StoreName)
	if err != nil {
		t.Fatal(err)
	}
	sync := buildSyncInbox(store, rec.transport())

	// A local revoke-purge leaves a DURABLE pending intent (survives offline).
	if _, err := store.Purge(msg.PurgeChat); err != nil {
		t.Fatalf("purge: %v", err)
	}
	if store.PurgeIntent() != msg.PurgeChat {
		t.Fatalf("precondition: want durable intent %q, got %q", msg.PurgeChat, store.PurgeIntent())
	}

	if err := sync(); err != nil {
		t.Fatalf("sync: %v", err)
	}

	if _, purges := rec.counts(); purges == 0 {
		t.Fatal("purge intent NOT wired: no server purge signal fired through the shipped SyncInbox closure")
	}
	if got := store.PurgeIntent(); got != "" {
		t.Fatalf("purge intent NOT cleared after server ack: still %q (FirePurgeIntent not wired into the shipped closure)", got)
	}
}
