package server

// Friend-control ingress tests (RES-FRIEND): the FriendControl decode-parity
// golden (VAL-FRIEND-003), and real-HTTP transcripts against the /v1/outbox
// route proving interpretation-not-storage (VAL-FRIEND-001), unknown-schema
// log+ack (VAL-FRIEND-004), server-side Transition application (VAL-FRIEND-005),
// illegal-action refusal (VAL-FRIEND-006), mTLS-identity actor binding
// (VAL-FRIEND-007), and the directed blocks relation (VAL-FRIEND-008).
//
// The edge assertions between HTTP steps read the SAME store instance the
// server mutates (the authoritative edge; the /v1 read ROUTE is the
// W-FRIEND-EDGE slice).

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// ---- VAL-FRIEND-003: decode-parity golden ---------------------------------

// TestFriendControl_ParityGolden pins the FriendControl frame field-for-field:
// for each of the 7 actions the frozen fixture bytes decode (round-trip) to the
// exact mirror-struct values, and the mirror re-marshals to the exact fixture
// bytes. Social's marshaller must produce these same bytes against the SAME
// fixture when internal/core/social lands — a field rename, key reorder, or
// type change on either side fails this golden.
func TestFriendControl_ParityGolden(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "friend_control_parity.golden"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	wantActions := []string{"request", "accept", "decline", "cancel", "unfriend", "block", "unblock"}
	sc := bufio.NewScanner(f)
	i := 0
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}
		if i >= len(wantActions) {
			t.Fatalf("fixture has more than %d frames", len(wantActions))
		}
		var fc friendControl
		if err := json.Unmarshal([]byte(line), &fc); err != nil {
			t.Fatalf("frame %d: decode: %v", i, err)
		}
		want := friendControl{SchemaVersion: "1", Action: wantActions[i], Peer: "dev-b"}
		if fc != want {
			t.Fatalf("frame %d decoded to %+v, want %+v", i, fc, want)
		}
		out, err := json.Marshal(fc)
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != line {
			t.Fatalf("frame %d: spine mirror marshals to %s, fixture pins %s (key/name/order drift)", i, out, line)
		}
		i++
	}
	if i != len(wantActions) {
		t.Fatalf("fixture holds %d frames, want %d (one per action)", i, len(wantActions))
	}
}

// ---- HTTP harness ----------------------------------------------------------

// recordingMsgStore satisfies store.MessageStore and records every Append so a
// test can prove a friend-msg NEVER creates a chat/inbox row (VAL-FRIEND-001).
type recordingMsgStore struct {
	mu      sync.Mutex
	appends []wire.Message
}

func (r *recordingMsgStore) Append(ctx context.Context, m wire.Message) (wire.Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m.Seq = int64(len(r.appends) + 1)
	r.appends = append(r.appends, m)
	return m, nil
}

func (r *recordingMsgStore) Since(ctx context.Context, devID string, since int64, limit int) ([]wire.Message, int64, error) {
	return nil, since, nil
}

func (r *recordingMsgStore) Close() error { return nil }

func (r *recordingMsgStore) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.appends)
}

// fHarness wires the agent surface with the HeaderAgentID identity seam (the
// documented mTLS stand-in: requireAgent resolves the same server-stamped dev
// id either way) plus a JSON slog capture for the structured-log assertions.
type fHarness struct {
	ts   *httptest.Server
	mem  *store.Memory
	msgs *recordingMsgStore
	logs *bytes.Buffer
}

func newFriendHarness(t *testing.T, withMessages bool) *fHarness {
	t.Helper()
	mem, err := store.New()
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	cfg := Config{
		Store:   mem,
		AgentID: HeaderAgentID,
		Logger:  slog.New(slog.NewJSONHandler(logs, nil)),
	}
	msgs := &recordingMsgStore{}
	if withMessages {
		cfg.Messages = msgs
	}
	ts := httptest.NewUnstartedServer(New(cfg))
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return &fHarness{ts: ts, mem: mem, msgs: msgs, logs: logs}
}

// postOutbox POSTs raw envelope bytes to /v1/outbox as dev and returns the
// status code + response body.
func (h *fHarness) postOutbox(t *testing.T, dev string, envelope []byte) (int, string) {
	t.Helper()
	req, err := http.NewRequest("POST", h.ts.URL+"/v1/outbox", bytes.NewReader(envelope))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Dev-ID", dev)
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.ts.Client().Do(req)
	if err != nil {
		t.Fatalf("POST /v1/outbox: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// friendEnv builds an Envelope{Kind:"friend-msg"} whose Body is the bare
// FriendControl frame — the canonical contract shape (VAL-FRIEND-001).
func friendEnv(t *testing.T, schema, action, peer string) []byte {
	t.Helper()
	frame := fmt.Sprintf(`{"schema_version":%q,"action":%q,"peer":%q}`, schema, action, peer)
	b, err := json.Marshal(wire.Envelope{Kind: wire.KindFriendMsg, Body: json.RawMessage(frame)})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// mustPostFriend asserts the friend-control 202 ack.
func (h *fHarness) mustPostFriend(t *testing.T, dev, action, peer string) {
	t.Helper()
	code, body := h.postOutbox(t, dev, friendEnv(t, "1", action, peer))
	if code != http.StatusAccepted || !strings.Contains(body, `"accepted"`) {
		t.Fatalf("friend-msg %s(%s→%s) = %d %s, want 202 accepted", action, dev, peer, code, body)
	}
}

func (h *fHarness) edge(t *testing.T, a, b string) (store.FriendEdge, error) {
	t.Helper()
	return h.mem.FriendEdge(context.Background(), a, b)
}

// ---- VAL-FRIEND-001: interpreted, not stored, not unknown ------------------

func TestFriendMsg_InterpretedNotStored(t *testing.T) {
	h := newFriendHarness(t, true)

	code, body := h.postOutbox(t, "dev-a", friendEnv(t, "1", "request", "dev-b"))
	if code != http.StatusAccepted {
		t.Fatalf("friend-msg = %d %s, want 202 (routed to friend-control, not rejected as unknown kind)", code, body)
	}
	// No chat/inbox row on ANY thread.
	if n := h.msgs.count(); n != 0 {
		t.Fatalf("friend-msg created %d message rows, want 0", n)
	}
	// ...while the friends-edge mutation resulted (authoritative edge).
	e, err := h.edge(t, "dev-a", "dev-b")
	if err != nil {
		t.Fatalf("edge after friend-msg: %v", err)
	}
	if e.State != store.EdgeStatePending || e.RequestedBy != "dev-a" {
		t.Fatalf("edge = %+v, want pending requested_by dev-a", e)
	}
	// The dedupe-id requirement of the chat path does NOT gate control frames:
	// the envelope above carried no id and was still interpreted.
}

// TestFriendMsg_NoMessageTransportStillInterprets: friend control is a spine
// control-plane path — it works on a server with NO MessageStore configured
// (chat 503s, friend-msg does not).
func TestFriendMsg_NoMessageTransportStillInterprets(t *testing.T) {
	h := newFriendHarness(t, false)

	code, _ := h.postOutbox(t, "dev-a", friendEnv(t, "1", "request", "dev-b"))
	if code != http.StatusAccepted {
		t.Fatalf("friend-msg without MessageStore = %d, want 202", code)
	}
	chat, err := json.Marshal(wire.Envelope{Kind: wire.KindChat, ID: "u-1", Body: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := h.postOutbox(t, "dev-a", chat); code != http.StatusServiceUnavailable {
		t.Fatalf("chat without MessageStore = %d, want 503", code)
	}
}

// ---- VAL-FRIEND-004: unknown schema_version is log+ack'd -------------------

func TestFriendMsg_UnknownSchemaVersionLogAck(t *testing.T) {
	h := newFriendHarness(t, true)

	code, body := h.postOutbox(t, "dev-a", friendEnv(t, "99", "request", "dev-b"))
	if code != http.StatusAccepted || !strings.Contains(body, `"accepted"`) {
		t.Fatalf("unknown schema = %d %s, want the normal 202 accepted response", code, body)
	}
	// NO friends-edge or blocks mutation.
	if _, err := h.edge(t, "dev-a", "dev-b"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown schema mutated the edge: %v", err)
	}
	if blocked, _ := h.mem.IsBlocked(context.Background(), "dev-a", "dev-b"); blocked {
		t.Fatal("unknown schema wrote a blocks row")
	}
	// A structured server log records the unknown schema_version.
	logs := h.logs.String()
	if !strings.Contains(logs, "unknown FriendControl schema_version") || !strings.Contains(logs, `"schema_version":"99"`) {
		t.Fatalf("structured log missing unknown-schema record:\n%s", logs)
	}
}

// ---- VAL-FRIEND-005: spine applies Transition server-side ------------------

func TestFriendMsg_ServerAppliesTransitions(t *testing.T) {
	h := newFriendHarness(t, true)

	// devA → request: friends(A,B) pending, RequestedBy=A.
	h.mustPostFriend(t, "dev-a", "request", "dev-b")
	e, err := h.edge(t, "dev-a", "dev-b")
	if err != nil || e.State != store.EdgeStatePending || e.RequestedBy != "dev-a" {
		t.Fatalf("after request: edge=%+v err=%v", e, err)
	}

	// devB → accept: state=accepted.
	h.mustPostFriend(t, "dev-b", "accept", "dev-a")
	if e, _ = h.edge(t, "dev-a", "dev-b"); e.State != store.EdgeStateAccepted {
		t.Fatalf("after accept: edge=%+v", e)
	}

	// devA → unfriend: edge gone. (The full request→accept→unfriend transcript.)
	h.mustPostFriend(t, "dev-a", "unfriend", "dev-b")
	if _, err = h.edge(t, "dev-a", "dev-b"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("after unfriend: err=%v, want ErrNotFound", err)
	}
}

// ---- VAL-FRIEND-006: illegal action → refused, edge unmutated --------------

func TestFriendMsg_IllegalActionNoMutation(t *testing.T) {
	h := newFriendHarness(t, true)

	// accept with no pending request from B.
	code, _ := h.postOutbox(t, "dev-a", friendEnv(t, "1", "accept", "dev-b"))
	if code != http.StatusConflict {
		t.Fatalf("illegal accept = %d, want 409", code)
	}
	if _, err := h.edge(t, "dev-a", "dev-b"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("illegal accept created/changed an edge: %v", err)
	}
}

// ---- VAL-FRIEND-007: actor = authenticated identity, peer = target only ----

func TestFriendMsg_ActorBoundToAuthenticatedIdentity(t *testing.T) {
	h := newFriendHarness(t, true)

	// devA's authenticated channel sends a frame that CLAIMS to be from
	// dev-mallory on every client-controllable field: the envelope dev_id AND a
	// nested Message{From:"dev-mallory"} carrying the frame in Message.Body.
	frame := []byte(`{"schema_version":"1","action":"request","peer":"dev-b"}`)
	nested, err := json.Marshal(wire.Message{From: "dev-mallory", Kind: wire.KindFriendMsg, Body: frame})
	if err != nil {
		t.Fatal(err)
	}
	env, err := json.Marshal(wire.Envelope{Kind: wire.KindFriendMsg, DevID: "dev-mallory", Body: nested})
	if err != nil {
		t.Fatal(err)
	}
	if code, body := h.postOutbox(t, "dev-a", env); code != http.StatusAccepted {
		t.Fatalf("spoofed-from friend-msg = %d %s, want 202", code, body)
	}

	// The edge is keyed to the AUTHENTICATED dev-a; RequestedBy reflects the
	// cert identity, and no edge exists for the claimed sender.
	e, err := h.edge(t, "dev-a", "dev-b")
	if err != nil || e.RequestedBy != "dev-a" {
		t.Fatalf("edge=%+v err=%v, want requested_by dev-a", e, err)
	}
	if _, err := h.edge(t, "dev-mallory", "dev-b"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("client-claimed identity dev-mallory produced an edge")
	}
}

// ---- VAL-FRIEND-008: block = directed relation separate from friends -------

func TestFriendMsg_BlockWritesDirectedRelation(t *testing.T) {
	h := newFriendHarness(t, true)
	ctx := context.Background()

	h.mustPostFriend(t, "dev-a", "request", "dev-b")
	h.mustPostFriend(t, "dev-b", "accept", "dev-a")
	h.mustPostFriend(t, "dev-a", "block", "dev-b")

	// Exactly the directed row (blocker=A, blocked=B).
	if blocked, _ := h.mem.IsBlocked(ctx, "dev-a", "dev-b"); !blocked {
		t.Fatal("blocks(dev-a, dev-b) missing after block")
	}
	if blocked, _ := h.mem.IsBlocked(ctx, "dev-b", "dev-a"); blocked {
		t.Fatal("blocks relation not directed: reverse row exists")
	}
	// friends never holds a state outside {pending,accepted} — the pair's edge
	// is dropped rather than assigned a "blocked" value (ADR-T5-4).
	if _, err := h.edge(t, "dev-a", "dev-b"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("friends edge after block: err=%v, want ErrNotFound", err)
	}
}

// TestFriendMsg_BlockPrivacy202: a request toward a blocking target returns the
// SAME 202 ack as a successful one and mutates nothing — the sender cannot
// probe the block (202-never-resolve).
func TestFriendMsg_BlockPrivacy202(t *testing.T) {
	h := newFriendHarness(t, true)

	h.mustPostFriend(t, "dev-b", "block", "dev-a")
	code, body := h.postOutbox(t, "dev-a", friendEnv(t, "1", "request", "dev-b"))
	if code != http.StatusAccepted || !strings.Contains(body, `"accepted"`) {
		t.Fatalf("blocked request = %d %s, want indistinguishable 202 accepted", code, body)
	}
	if _, err := h.edge(t, "dev-a", "dev-b"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("blocked request wrote a friends edge")
	}
}

// ---- malformed / invalid frames --------------------------------------------

func TestFriendMsg_BadFrames(t *testing.T) {
	h := newFriendHarness(t, true)

	post := func(body string) int {
		env, err := json.Marshal(wire.Envelope{Kind: wire.KindFriendMsg, Body: json.RawMessage(body)})
		if err != nil {
			t.Fatal(err)
		}
		code, _ := h.postOutbox(t, "dev-a", env)
		return code
	}

	// Valid JSON that is not a FriendControl object → frame decode fails → 400.
	if code := post(`[1,2,3]`); code != http.StatusBadRequest {
		t.Fatalf("malformed frame = %d, want 400", code)
	}
	if code := post(`{"schema_version":"1","action":"request","peer":""}`); code != http.StatusBadRequest {
		t.Fatalf("empty peer = %d, want 400", code)
	}
	if code := post(`{"schema_version":"1","action":"request","peer":"dev-a"}`); code != http.StatusBadRequest {
		t.Fatalf("self peer = %d, want 400", code)
	}
	if code := post(`{"schema_version":"1","action":"poke","peer":"dev-b"}`); code != http.StatusBadRequest {
		t.Fatalf("unknown v1 action = %d, want 400", code)
	}
	// None of the rejects wrote anything.
	if _, err := h.edge(t, "dev-a", "dev-b"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("a rejected frame mutated the edge")
	}
}
