package server_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/server"
	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// agentHarness is an mTLS-fronted server with a live SQLite messages store,
// exercising the dev-agent transport routes as the real surface.
type agentHarness struct {
	srv        *server.Server
	db         *store.MessageDB
	fx         *store.Fixture
	client     func(devID string) *http.Client
	noCert     *http.Client
	ca         *testCA
	serverPool *x509.CertPool
	baseURL    string
}

func newAgentHarness(t *testing.T) *agentHarness {
	t.Helper()
	path := filepath.Join(t.TempDir(), "messages.db")
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(0x22 ^ (i * 3))
	}
	db, err := store.OpenMessageDB(path, key)
	if err != nil {
		t.Fatalf("OpenMessageDB: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	// The seeded fixture is the control-plane store the admin config routes mutate;
	// its device list (dev-alice, dev-bob, …) is the affected-device set the
	// desired-changed emitter fans out over.
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed store: %v", err)
	}

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := server.New(server.Config{
		Store:    fx.Store,
		Messages: db,
		AgentID:  server.MTLSAgentID,
		Auth:     server.HeaderAuth,
		Logger:   quiet,
	})
	ca := newTestCA(t)
	ts, clientFor, noCert, serverPool := startMTLS(t, srv, ca)
	return &agentHarness{
		srv:        srv,
		db:         db,
		fx:         fx,
		client:     clientFor,
		noCert:     noCert,
		ca:         ca,
		serverPool: serverPool,
		baseURL:    ts.URL,
	}
}

// adminReq issues an admin request over the mTLS transport (any client cert
// satisfies the transport gate; the RBAC principal comes from the X-Dev-* headers
// HeaderAuth reads). It is how the test drives the REAL /v1 config mutations that
// must emit a desired-changed nudge.
func (h *agentHarness) adminReq(t *testing.T, method, path, role, sub string, body []byte) *http.Response {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, h.baseURL+path, rdr)
	if err != nil {
		t.Fatalf("new admin request: %v", err)
	}
	req.Header.Set("X-Dev-Role", role)
	req.Header.Set("X-Dev-Sub", sub)
	resp, err := h.client("admin-" + sub).Do(req)
	if err != nil {
		t.Fatalf("admin %s %s: %v", method, path, err)
	}
	return resp
}

// setOrgDefaultFourEyes drives the REAL four-eyes org-default flow over HTTP: an
// Admin PUTs (config,rev) as org default (→ pending approval), then a DISTINCT
// Approver co-signs, which APPLIES the change server-side. Applying it moves every
// device's resolved desired state, so it is the client-reachable production trigger
// of wire.EventDesiredChanged.
func (h *agentHarness) setOrgDefaultFourEyes(t *testing.T, configID, rev string) {
	t.Helper()
	resp := h.adminReq(t, "PUT", "/v1/configs/"+configID+"/default", "Admin", "admin-1",
		mustJSON(setDefaultBody{Rev: rev}))
	if resp.StatusCode != http.StatusAccepted {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("set org default status = %d, want 202 (body %s)", resp.StatusCode, b)
	}
	var pend struct {
		ApprovalID string `json:"approval_id"`
	}
	json.NewDecoder(resp.Body).Decode(&pend)
	resp.Body.Close()
	if pend.ApprovalID == "" {
		t.Fatal("set org default returned no approval_id")
	}

	appr := h.adminReq(t, "POST", "/v1/approvals/"+pend.ApprovalID+"/approve", "Approver", "appr-2", nil)
	if appr.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(appr.Body)
		appr.Body.Close()
		t.Fatalf("approve status = %d, want 200 (body %s)", appr.StatusCode, b)
	}
	appr.Body.Close()
}

// setDefaultBody mirrors the PUT /v1/configs/{id}/default request body.
type setDefaultBody struct {
	Rev string `json:"rev"`
}

// postOutbox POSTs a chat envelope to threadID as devID and returns the assigned seq.
func (h *agentHarness) postOutbox(t *testing.T, devID, threadID, id, body string) int64 {
	t.Helper()
	inner := wire.Message{
		SchemaVersion: "1", EnvelopeV: "1", ThreadID: threadID,
		Kind: wire.KindChat, Body: []byte(body),
	}
	innerJSON, _ := json.Marshal(inner)
	env := wire.Envelope{SchemaVersion: "1", Kind: wire.KindChat, ID: id, Body: innerJSON}
	envJSON, _ := json.Marshal(env)

	resp, err := h.client(devID).Post(h.baseURL+"/v1/outbox", "application/json", bytes.NewReader(envJSON))
	if err != nil {
		t.Fatalf("POST /v1/outbox: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("outbox status = %d, body %s", resp.StatusCode, b)
	}
	var out wire.OutboxResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode outbox: %v", err)
	}
	return out.Seq
}

func (h *agentHarness) getInbox(t *testing.T, devID string, since int64) wire.InboxResponse {
	t.Helper()
	resp, err := h.client(devID).Get(fmt.Sprintf("%s/v1/inbox?since=%d", h.baseURL, since))
	if err != nil {
		t.Fatalf("GET /v1/inbox: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("inbox status = %d, body %s", resp.StatusCode, b)
	}
	var in wire.InboxResponse
	if err := json.NewDecoder(resp.Body).Decode(&in); err != nil {
		t.Fatalf("decode inbox: %v", err)
	}
	return in
}

// TestProto001_InboxPagination_MTLS is the VAL-PROTO-001 mTLS transcript: seed
// seq 1..5, ?since=2 → 3,4,5 with next=5, ?since=5 → empty.
func TestProto001_InboxPagination_MTLS(t *testing.T) {
	h := newAgentHarness(t)
	thread := store.ThreadAdmin("dev-alice")
	for i := 1; i <= 5; i++ {
		seq := h.postOutbox(t, "dev-alice", thread, fmt.Sprintf("p1-u%d", i), fmt.Sprintf("msg-%d", i))
		if seq != int64(i) {
			t.Fatalf("outbox %d assigned seq %d, want %d", i, seq, i)
		}
	}

	page := h.getInbox(t, "dev-alice", 2)
	var seqs []int64
	for _, m := range page.Messages {
		seqs = append(seqs, m.Seq)
	}
	if fmt.Sprint(seqs) != "[3 4 5]" {
		t.Fatalf("?since=2 seqs = %v, want [3 4 5]", seqs)
	}
	if page.Next != 5 {
		t.Fatalf("?since=2 next = %d, want 5", page.Next)
	}
	// Bodies decrypt end-to-end through the store.
	if string(page.Messages[0].Body) != "msg-3" {
		t.Fatalf("first body = %q, want msg-3", page.Messages[0].Body)
	}

	empty := h.getInbox(t, "dev-alice", page.Next)
	if len(empty.Messages) != 0 {
		t.Fatalf("?since=next returned %d messages, want empty", len(empty.Messages))
	}
	if empty.Next != page.Next {
		t.Fatalf("?since=next next = %d, want unchanged %d", empty.Next, page.Next)
	}
	t.Logf("mTLS inbox transcript: since=2 → %v next=%d; since=%d → empty", seqs, page.Next, page.Next)
}

// TestProto001_InboxMultiThreadNoLoss_MTLS corroborates VAL-MSG-CURSOR-001 on the
// REAL /v1/inbox mTLS surface: a device in TWO threads with MORE than a page-size
// worth of INTERLEAVED messages — one thread deliberately lagging (its per-thread
// seq far below the other's) — is drained by polling GET /v1/inbox?since=Next
// until empty. Every message in BOTH threads is delivered exactly once (zero loss,
// zero duplication) and InboxResponse.Next round-trips as the global pull cursor
// across pages. The transport OUTBOX append path is separately proven by
// TestProto001/002; here it is bulk-seeded through the store so the total exceeds
// the server's default page size and forces genuine multi-page HTTP pagination.
func TestProto001_InboxMultiThreadNoLoss_MTLS(t *testing.T) {
	h := newAgentHarness(t)
	ctx := context.Background()
	admin := store.ThreadAdmin("dev-alice")          // heavy thread
	peer := store.ThreadPeer("dev-alice", "dev-bob") // lagging thread

	// > default page size (500), interleaved, with `peer` lagging (1 of every 4).
	const total = 800
	want := make(map[string]string, total)       // client_uuid -> body
	wantThread := make(map[string]string, total) // client_uuid -> thread
	for i := 0; i < total; i++ {
		thread := admin
		if i%4 == 3 {
			thread = peer
		}
		uuid := fmt.Sprintf("mt-%d", i)
		body := fmt.Sprintf("b-%d", i)
		if _, err := h.db.Append(ctx, wire.Message{
			ThreadID: thread, From: "dev-alice", Kind: wire.KindChat,
			Body: []byte(body), ClientUUID: uuid,
		}); err != nil {
			t.Fatalf("seed append %d: %v", i, err)
		}
		want[uuid] = body
		wantThread[uuid] = thread
	}

	got := map[string]int{}
	gotThread := map[string]string{}
	since := int64(0)
	pages := 0
	for {
		in := h.getInbox(t, "dev-alice", since)
		for _, m := range in.Messages {
			got[m.ClientUUID]++
			gotThread[m.ClientUUID] = m.ThreadID
			if string(m.Body) != want[m.ClientUUID] {
				t.Errorf("body for %s = %q, want %q (decrypt round-trip)", m.ClientUUID, m.Body, want[m.ClientUUID])
			}
		}
		if len(in.Messages) == 0 {
			if in.Next != since {
				t.Fatalf("empty page advanced cursor %d -> %d", since, in.Next)
			}
			break
		}
		if in.Next <= since {
			t.Fatalf("non-empty page did not advance Next: since=%d next=%d", since, in.Next)
		}
		since = in.Next
		pages++
		if pages > total {
			t.Fatalf("pagination did not terminate (pages=%d)", pages)
		}
	}
	if pages < 2 {
		t.Fatalf("only %d HTTP page(s) — must exercise multi-page Next continuation", pages)
	}
	if len(got) != total {
		t.Fatalf("distinct delivered = %d, want %d (loss or duplication)", len(got), total)
	}
	perThread := map[string]int{}
	for uuid := range got {
		if got[uuid] != 1 {
			t.Errorf("message %s delivered %d times, want 1", uuid, got[uuid])
		}
		perThread[gotThread[uuid]]++
	}
	// The lagging peer thread is delivered IN FULL over HTTP pagination — the exact
	// case a scalar per-thread-seq cursor masked forever.
	if perThread[peer] != total/4 {
		t.Errorf("lagging thread %s delivered %d, want %d (lagging-thread loss)", peer, perThread[peer], total/4)
	}
	if perThread[admin] != total-total/4 {
		t.Errorf("heavy thread %s delivered %d, want %d", admin, perThread[admin], total-total/4)
	}
	t.Logf("mTLS multi-thread no-loss: %d messages across 2 threads drained over %d HTTP pages (peer=%d admin=%d), 0 loss / 0 dup",
		total, pages, perThread[peer], perThread[admin])
}

// TestProto001_RequiresClientCert proves the routes are mTLS-gated: a client with
// no certificate cannot complete the handshake.
func TestProto001_RequiresClientCert(t *testing.T) {
	h := newAgentHarness(t)
	// This client TRUSTS the server cert but presents NO client cert, so the only
	// possible failure is the mTLS client-cert requirement.
	_, err := h.noCert.Get(h.baseURL + "/v1/inbox?since=0")
	if err == nil {
		t.Fatal("GET without a client cert succeeded; want mTLS handshake failure")
	}
	t.Logf("no-client-cert request correctly rejected: %v", err)
}

// TestProto002_OutboxDedupe is the VAL-PROTO-002 mTLS transcript: POST an
// envelope, record seq, re-POST the identical envelope (same ID), assert the seq
// is unchanged and exactly one row exists for that client_uuid.
func TestProto002_OutboxDedupe(t *testing.T) {
	h := newAgentHarness(t)
	thread := store.ThreadAdmin("dev-alice")

	seq1 := h.postOutbox(t, "dev-alice", thread, "dedupe-uuid", "same body")
	seq2 := h.postOutbox(t, "dev-alice", thread, "dedupe-uuid", "same body")
	if seq1 != seq2 {
		t.Fatalf("re-POST seq = %d, want unchanged %d", seq2, seq1)
	}

	// Exactly one message survives for that dev/thread.
	page := h.getInbox(t, "dev-alice", 0)
	rows := 0
	for _, m := range page.Messages {
		if m.ThreadID == thread {
			rows++
		}
	}
	if rows != 1 {
		t.Fatalf("thread has %d messages after dedupe, want exactly 1", rows)
	}
	t.Logf("mTLS outbox dedupe: first seq=%d, re-POST seq=%d, rows=%d", seq1, seq2, rows)
}

// TestProto002_UnacceptedKindRejected proves the accepted kind set is enforced.
func TestProto002_UnacceptedKindRejected(t *testing.T) {
	h := newAgentHarness(t)
	env := wire.Envelope{
		SchemaVersion: "1", Kind: "totally-unknown", ID: "k1",
		Body: mustJSON(wire.Message{ThreadID: store.ThreadAdmin("dev-alice")}),
	}
	resp, err := h.client("dev-alice").Post(h.baseURL+"/v1/outbox", "application/json", bytes.NewReader(mustJSON(env)))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unaccepted kind status = %d, want 400", resp.StatusCode)
	}
}

// ---- VAL-PROTO-003: SSE nudge ---------------------------------------------

// sseReader reads SSE frames off a streaming response body.
type sseFrame struct {
	id, event, data string
}

func readSSE(t *testing.T, br *bufio.Reader, n int, timeout time.Duration) []sseFrame {
	t.Helper()
	type result struct {
		frames []sseFrame
		err    error
	}
	done := make(chan result, 1)
	go func() {
		var frames []sseFrame
		var cur sseFrame
		for len(frames) < n {
			line, err := br.ReadString('\n')
			if err != nil {
				done <- result{frames, err}
				return
			}
			line = strings.TrimRight(line, "\r\n")
			switch {
			case line == "":
				if cur != (sseFrame{}) {
					frames = append(frames, cur)
					cur = sseFrame{}
				}
			case strings.HasPrefix(line, "id: "):
				cur.id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "event: "):
				cur.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				cur.data = strings.TrimPrefix(line, "data: ")
			}
		}
		done <- result{frames, nil}
	}()
	select {
	case r := <-done:
		if r.err != nil && len(r.frames) < n {
			t.Fatalf("read SSE: got %d/%d frames, err %v", len(r.frames), n, r.err)
		}
		return r.frames
	case <-time.After(timeout):
		t.Fatalf("timed out waiting for %d SSE frames", n)
		return nil
	}
}

// openNudge opens an SSE stream as devID with an optional Last-Event-ID.
func (h *agentHarness) openNudge(t *testing.T, devID, lastEventID string) (*http.Response, *bufio.Reader, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", h.baseURL+"/v1/nudge", nil)
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	resp, err := h.client(devID).Do(req)
	if err != nil {
		cancel()
		t.Fatalf("open nudge: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("nudge status = %d, want 200", resp.StatusCode)
	}
	return resp, bufio.NewReader(resp.Body), cancel
}

// TestProto003_Nudge_EventsAndReplay is the VAL-PROTO-003 SSE integration: an
// inbound message emits an `inbox` event and a desired change emits
// `desired-changed`, both with monotonic ids; a reconnect with Last-Event-ID set
// mid-stream replays only later events (no gap, no dup).
func TestProto003_Nudge_EventsAndReplay(t *testing.T) {
	h := newAgentHarness(t)

	resp, br, cancel := h.openNudge(t, "dev-alice", "")
	defer func() { cancel(); resp.Body.Close() }()

	// Trigger an inbound message from bob into the shared peer thread → alice's
	// stream gets an `inbox` event (the real outbox → nudge path).
	peer := store.ThreadPeer("dev-alice", "dev-bob")
	h.postOutbox(t, "dev-bob", peer, "n-inbox-1", "hi alice")
	// Trigger a REAL desired-state change: an admin promotes a config rev to the org
	// default (four-eyes co-signed). Applying it changes every device's resolved
	// GET /v1/desired, so the server emits `desired-changed` to alice's stream —
	// driven entirely by client-reachable HTTP, NOT an in-process PublishNudge.
	cfg, err := h.fx.Store.Config(context.Background(), "cfg-baseline")
	if err != nil {
		t.Fatalf("read seeded config: %v", err)
	}
	if len(cfg.Revs) == 0 {
		t.Fatal("seeded config has no revs to promote")
	}
	h.setOrgDefaultFourEyes(t, "cfg-baseline", cfg.Revs[0].Rev)

	frames := readSSE(t, br, 2, 5*time.Second)
	if frames[0].event != wire.EventInbox {
		t.Fatalf("frame 0 event = %q, want %q", frames[0].event, wire.EventInbox)
	}
	if frames[1].event != wire.EventDesiredChanged {
		t.Fatalf("frame 1 event = %q, want %q", frames[1].event, wire.EventDesiredChanged)
	}
	id0, _ := strconv.ParseInt(frames[0].id, 10, 64)
	id1, _ := strconv.ParseInt(frames[1].id, 10, 64)
	if id1 <= id0 {
		t.Fatalf("ids not monotonic: %d then %d", id0, id1)
	}
	t.Logf("nudge events: %s#%d then %s#%d", frames[0].event, id0, frames[1].event, id1)

	// Publish one more event AFTER id0 so a reconnect at Last-Event-ID=id0 should
	// replay id1 (desired-changed) and the new one — but NOT id0.
	h.srv.PublishNudge("dev-alice", server.EventFreeze, map[string]string{"until": "later"})

	// Reconnect carrying Last-Event-ID = id0 (the inbox event's id).
	resp2, br2, cancel2 := h.openNudge(t, "dev-alice", frames[0].id)
	defer func() { cancel2(); resp2.Body.Close() }()
	replay := readSSE(t, br2, 2, 5*time.Second)
	for _, f := range replay {
		fid, _ := strconv.ParseInt(f.id, 10, 64)
		if fid <= id0 {
			t.Fatalf("replay included id %d ≤ Last-Event-ID %d (gap/dup violation)", fid, id0)
		}
	}
	if replay[0].id != frames[1].id {
		t.Fatalf("replay first id = %s, want %s (only later events)", replay[0].id, frames[1].id)
	}
	t.Logf("Last-Event-ID=%s replayed ids %s,%s (only later events)", frames[0].id, replay[0].id, replay[1].id)
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
