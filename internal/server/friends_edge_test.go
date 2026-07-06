package server

// W-FRIEND-EDGE surface tests: the authoritative GET /v1/friends edge read
// (VAL-FRIEND-014), block privacy/asymmetry in that read (VAL-FRIEND-010),
// unblock semantics over HTTP (VAL-FRIEND-009), chat block-drop-at-ingress
// (VAL-FRIEND-011) with the indistinguishable accept (VAL-FRIEND-012),
// block-drop preceding the Transition table (VAL-FRIEND-013), the offboarding
// revoke route (VAL-FRIEND-015/016), and the per-cert token bucket throttling
// POST /v1/outbox ingress (VAL-SEC-017 companion evidence).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// eHarness is the edge-read/block-drop harness: header-seam agent identity +
// header-seam admin auth over a REAL MessageDB (so seq assignment, dedupe, and
// the high-water seed all run the production paths), with the Server retained
// for white-box nudge-buffer assertions.
type eHarness struct {
	ts  *httptest.Server
	srv *Server
	mem *store.Memory
	db  *store.MessageDB
}

func newEdgeHarness(t *testing.T) *eHarness {
	t.Helper()
	mem, err := store.New()
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(0x5a ^ i)
	}
	db, err := store.OpenMessageDB(":memory:", key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	srv := New(Config{
		Store:    mem,
		Messages: db,
		AgentID:  HeaderAgentID,
		Auth:     HeaderAuth,
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	ts := httptest.NewUnstartedServer(srv)
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return &eHarness{ts: ts, srv: srv, mem: mem, db: db}
}

func (h *eHarness) do(t *testing.T, method, path, dev string, body []byte) (int, string) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, h.ts.URL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if dev != "" {
		req.Header.Set("X-Dev-ID", dev)
	}
	resp, err := h.ts.Client().Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// friends reads dev's authoritative edge set via the real route.
func (h *eHarness) friends(t *testing.T, dev string) (int, string, []wire.FriendEdge) {
	t.Helper()
	code, body := h.do(t, "GET", "/v1/friends", dev, nil)
	var fr wire.FriendsResponse
	if code == http.StatusOK {
		if err := json.Unmarshal([]byte(body), &fr); err != nil {
			t.Fatalf("friends response %q: %v", body, err)
		}
	}
	return code, body, fr.Edges
}

// friendAction posts a friend-msg control frame as dev.
func (h *eHarness) friendAction(t *testing.T, dev, action, peer string) (int, string) {
	t.Helper()
	frame := fmt.Sprintf(`{"schema_version":"1","action":%q,"peer":%q}`, action, peer)
	env, err := json.Marshal(wire.Envelope{Kind: wire.KindFriendMsg, Body: json.RawMessage(frame)})
	if err != nil {
		t.Fatal(err)
	}
	return h.do(t, "POST", "/v1/outbox", dev, env)
}

func (h *eHarness) mustFriend(t *testing.T, dev, action, peer string) {
	t.Helper()
	if code, body := h.friendAction(t, dev, action, peer); code != http.StatusAccepted {
		t.Fatalf("friend %s(%s→%s) = %d %s, want 202", action, dev, peer, code, body)
	}
}

// chat posts a chat message from dev into thread and returns (status, body).
func (h *eHarness) chat(t *testing.T, dev, thread, uuid, text string) (int, string) {
	t.Helper()
	msg := wire.Message{
		SchemaVersion: "1", ThreadID: thread, Kind: "chat",
		EnvelopeV: "1", Body: []byte(text), ClientUUID: uuid,
	}
	msgJSON, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	env, err := json.Marshal(wire.Envelope{SchemaVersion: "1", Kind: "chat", ID: uuid, Body: msgJSON})
	if err != nil {
		t.Fatal(err)
	}
	return h.do(t, "POST", "/v1/outbox", dev, env)
}

// inbox pulls dev's authoritative inbox.
func (h *eHarness) inbox(t *testing.T, dev string, since int64) wire.InboxResponse {
	t.Helper()
	code, body := h.do(t, "GET", fmt.Sprintf("/v1/inbox?since=%d", since), dev, nil)
	if code != http.StatusOK {
		t.Fatalf("inbox(%s) = %d %s", dev, code, body)
	}
	var ir wire.InboxResponse
	if err := json.Unmarshal([]byte(body), &ir); err != nil {
		t.Fatal(err)
	}
	return ir
}

// nudgeReplay returns every nudge event ever published to dev's stream.
func (h *eHarness) nudgeReplay(dev string) int {
	_, unsub, replay := h.srv.nudge.stream(dev).subscribe(0)
	unsub()
	return len(replay)
}

// ---- VAL-FRIEND-014: authoritative edge read -------------------------------

// TestFriendsRead_AuthoritativeEdgeSet: the route returns exactly the
// server-applied Transition results as {PeerID, State, RequestedBy, UpdatedAt}
// rows — pending derivable as out/in from RequestedBy, then accepted — and no
// client-supplied input can override the returned set.
func TestFriendsRead_AuthoritativeEdgeSet(t *testing.T) {
	h := newEdgeHarness(t)

	// Empty state is a concrete empty array.
	code, body, edges := h.friends(t, "dev-a")
	if code != http.StatusOK || len(edges) != 0 || !strings.Contains(body, `"edges":[]`) {
		t.Fatalf("empty read = %d %s, want 200 with concrete empty edges", code, body)
	}

	h.mustFriend(t, "dev-a", "request", "dev-b")
	_, _, aEdges := h.friends(t, "dev-a")
	if len(aEdges) != 1 || aEdges[0].PeerID != "dev-b" || aEdges[0].State != "pending" ||
		aEdges[0].RequestedBy != "dev-a" || aEdges[0].UpdatedAt.IsZero() {
		t.Fatalf("A after request = %+v, want dev-b pending requested_by=dev-a", aEdges)
	}
	_, _, bEdges := h.friends(t, "dev-b")
	if len(bEdges) != 1 || bEdges[0].PeerID != "dev-a" || bEdges[0].State != "pending" || bEdges[0].RequestedBy != "dev-a" {
		t.Fatalf("B after request = %+v, want dev-a pending requested_by=dev-a (pending_in derivable)", bEdges)
	}

	h.mustFriend(t, "dev-b", "accept", "dev-a")
	for _, dev := range []string{"dev-a", "dev-b"} {
		_, _, edges := h.friends(t, dev)
		if len(edges) != 1 || edges[0].State != "accepted" {
			t.Fatalf("%s after accept = %+v, want one accepted edge", dev, edges)
		}
	}

	// A client-asserted value never overrides the authoritative set: query
	// params and a request body are ignored by the read.
	code, _, forged := h.friends(t, "dev-a")
	if code != http.StatusOK {
		t.Fatalf("read = %d", code)
	}
	code2, body2 := h.do(t, "GET", "/v1/friends?state=blocked&peer_id=dev-x", "dev-a",
		[]byte(`{"edges":[{"peer_id":"dev-x","state":"accepted"}]}`))
	if code2 != http.StatusOK {
		t.Fatalf("forged-input read = %d %s", code2, body2)
	}
	var fr wire.FriendsResponse
	if err := json.Unmarshal([]byte(body2), &fr); err != nil {
		t.Fatal(err)
	}
	if len(fr.Edges) != len(forged) || fr.Edges[0] != forged[0] {
		t.Fatalf("client input changed the authoritative set: %+v vs %+v", fr.Edges, forged)
	}

	// The read is agent-authenticated.
	if code, _ := h.do(t, "GET", "/v1/friends", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated read = %d, want 401", code)
	}
}

// ---- VAL-FRIEND-010: block privacy — asymmetric views ----------------------

// TestFriendsRead_BlockAsymmetry: after A blocks B, A's read reflects the
// block while B's read carries NO trace of it — no blocked_in field, state, or
// peer row; B observes plain stranger.
func TestFriendsRead_BlockAsymmetry(t *testing.T) {
	h := newEdgeHarness(t)
	h.mustFriend(t, "dev-a", "request", "dev-b")
	h.mustFriend(t, "dev-b", "accept", "dev-a")
	h.mustFriend(t, "dev-a", "block", "dev-b")

	_, _, aEdges := h.friends(t, "dev-a")
	if len(aEdges) != 1 || aEdges[0].PeerID != "dev-b" || aEdges[0].State != "blocked" {
		t.Fatalf("blocker view = %+v, want [dev-b blocked]", aEdges)
	}
	code, bBody, bEdges := h.friends(t, "dev-b")
	if code != http.StatusOK || len(bEdges) != 0 {
		t.Fatalf("blocked party view = %d %+v, want 200 with zero rows (plain stranger)", code, bEdges)
	}
	// The raw response carries no oracle at all: no blocked marker, no dev-a row.
	if strings.Contains(bBody, "blocked") || strings.Contains(bBody, "dev-a") {
		t.Fatalf("blocked party response leaks a block oracle: %s", bBody)
	}
}

// ---- VAL-FRIEND-009: unblock returns the pair to stranger ------------------

// TestUnblock_ReturnsToStranger_HTTP: unblock removes the directed blocks row;
// the pair is stranger; the prior ACCEPTED friendship is never restored (an
// accept without a fresh request is rejected 409); a fresh request→accept
// lifecycle works.
func TestUnblock_ReturnsToStranger_HTTP(t *testing.T) {
	ctx := context.Background()
	h := newEdgeHarness(t)
	h.mustFriend(t, "dev-a", "request", "dev-b")
	h.mustFriend(t, "dev-b", "accept", "dev-a")
	h.mustFriend(t, "dev-a", "block", "dev-b")
	h.mustFriend(t, "dev-a", "unblock", "dev-b")

	if ok, _ := h.mem.IsBlocked(ctx, "dev-a", "dev-b"); ok {
		t.Fatal("blocks row (a→b) survived unblock")
	}
	for _, dev := range []string{"dev-a", "dev-b"} {
		if _, _, edges := h.friends(t, dev); len(edges) != 0 {
			t.Fatalf("%s view after unblock = %+v, want stranger (no rows)", dev, edges)
		}
	}
	// The prior accepted friendship is NOT restored: accept without a fresh
	// request is illegal from stranger — both directions.
	for _, pair := range [][2]string{{"dev-b", "dev-a"}, {"dev-a", "dev-b"}} {
		if code, _ := h.friendAction(t, pair[0], "accept", pair[1]); code != http.StatusConflict {
			t.Fatalf("accept %s→%s after unblock = %d, want 409 (re-friending needs a fresh request)", pair[0], pair[1], code)
		}
	}
	// A fresh lifecycle works.
	h.mustFriend(t, "dev-a", "request", "dev-b")
	h.mustFriend(t, "dev-b", "accept", "dev-a")
	if _, _, edges := h.friends(t, "dev-a"); len(edges) != 1 || edges[0].State != "accepted" {
		t.Fatalf("fresh lifecycle edge = %+v", edges)
	}
}

// ---- VAL-FRIEND-011: block-drop-at-ingress ---------------------------------

// TestBlockDrop_NeverStoredNeverDelivered: with B blocking A, A's chat into
// the peer:A+B thread is 202-style accepted but creates NO messages row, never
// appears in B's authoritative inbox across subsequent polls, and publishes no
// nudge to B — while an unblocked sender's message flows normally.
func TestBlockDrop_NeverStoredNeverDelivered(t *testing.T) {
	ctx := context.Background()
	h := newEdgeHarness(t)
	h.mustFriend(t, "dev-b", "block", "dev-a")

	thread := store.ThreadPeer("dev-a", "dev-b")
	code, body := h.chat(t, "dev-a", thread, "cu-blocked-1", "hello?")
	if code != http.StatusOK || !strings.Contains(body, `"seq"`) {
		t.Fatalf("blocked send = %d %s, want the normal accept with a seq", code, body)
	}

	// Never delivered: B's authoritative inbox stays empty across polls.
	for i := 0; i < 3; i++ {
		if ir := h.inbox(t, "dev-b", 0); len(ir.Messages) != 0 {
			t.Fatalf("poll %d: blocked message reached B's inbox: %+v", i, ir.Messages)
		}
	}
	// No messages row persisted anywhere — the SENDER's own thread view is
	// empty too (nothing was appended for the thread at all).
	if page, _, err := h.db.Since(ctx, "dev-a", 0, 0); err != nil || len(page) != 0 {
		t.Fatalf("a messages row was persisted for the dropped send: %+v err=%v", page, err)
	}
	// No nudge was published to B for the drop.
	if n := h.nudgeReplay("dev-b"); n != 0 {
		t.Fatalf("B received %d nudge events for a dropped send, want 0", n)
	}

	// Control — the transport itself works: C (unblocked) reaches B.
	if code, _ := h.chat(t, "dev-c", store.ThreadPeer("dev-b", "dev-c"), "cu-ok-1", "hi B"); code != http.StatusOK {
		t.Fatalf("control send failed: %d", code)
	}
	ir := h.inbox(t, "dev-b", 0)
	if len(ir.Messages) != 1 || ir.Messages[0].From != "dev-c" {
		t.Fatalf("B inbox = %+v, want exactly the control message from dev-c", ir.Messages)
	}
	if n := h.nudgeReplay("dev-b"); n != 1 {
		t.Fatalf("B nudge events = %d, want exactly 1 (the control send only)", n)
	}
}

// ---- VAL-FRIEND-012: 202-accept-never-resolve is indistinguishable ---------

// TestBlockDrop_ResponseIndistinguishable: the response to a blocked send has
// the SAME status code and body shape as a normally-delivered send, with a
// plausible seq that continues the thread's real progression (high-water
// seeded), stays dedupe-stable across an at-least-once retry, and advances
// monotonically for distinct sends — no error, field, or header discloses the
// block.
func TestBlockDrop_ResponseIndistinguishable(t *testing.T) {
	h := newEdgeHarness(t)
	thread := store.ThreadPeer("dev-a", "dev-b")

	// Real pre-block traffic: the thread's seq progression reaches 2.
	if code, body := h.chat(t, "dev-a", thread, "cu-pre-1", "hi"); code != http.StatusOK || !strings.Contains(body, `"seq":1`) {
		t.Fatalf("pre-block send 1 = %d %s", code, body)
	}
	if code, body := h.chat(t, "dev-b", thread, "cu-pre-2", "hey"); code != http.StatusOK || !strings.Contains(body, `"seq":2`) {
		t.Fatalf("pre-block send 2 = %d %s", code, body)
	}

	h.mustFriend(t, "dev-b", "block", "dev-a")

	// The comparison pair the contract names: identical sends when blocked vs
	// to a non-blocking peer.
	normCode, normBody := h.chat(t, "dev-a", store.ThreadPeer("dev-a", "dev-c"), "cu-norm-1", "identical text")
	blockCode, blockBody := h.chat(t, "dev-a", thread, "cu-blk-1", "identical text")

	if blockCode != normCode {
		t.Fatalf("status distinguishable: blocked=%d normal=%d", blockCode, normCode)
	}
	var normResp, blockResp map[string]any
	if err := json.Unmarshal([]byte(normBody), &normResp); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(blockBody), &blockResp); err != nil {
		t.Fatal(err)
	}
	if len(normResp) != len(blockResp) {
		t.Fatalf("body shape distinguishable: normal=%s blocked=%s", normBody, blockBody)
	}
	for k := range normResp {
		if _, ok := blockResp[k]; !ok {
			t.Fatalf("body key set distinguishable: normal=%s blocked=%s", normBody, blockBody)
		}
	}
	seq, ok := blockResp["seq"].(float64)
	if !ok || seq < 1 {
		t.Fatalf("blocked response seq %v is not a plausible ack", blockResp["seq"])
	}
	// Plausible = continues the thread's REAL progression (2 real messages → 3).
	if int64(seq) != 3 {
		t.Fatalf("blocked seq = %v, want 3 (continues the observed thread progression)", seq)
	}

	// At-least-once retry of the SAME envelope id returns the SAME seq — the
	// dedupe behavior a delivered send exhibits.
	if _, retryBody := h.chat(t, "dev-a", thread, "cu-blk-1", "identical text"); retryBody != blockBody {
		t.Fatalf("retry distinguishable: first=%s retry=%s", blockBody, retryBody)
	}
	// A distinct blocked send advances monotonically, like a live thread.
	if _, nextBody := h.chat(t, "dev-a", thread, "cu-blk-2", "again"); !strings.Contains(nextBody, `"seq":4`) {
		t.Fatalf("second blocked send = %s, want seq 4", nextBody)
	}
}

// ---- VAL-FRIEND-013: block-drop precedes the Transition table --------------

// TestBlockDrop_FriendRequestCreatesNoPendingEdge: with B blocking A, A's
// friend-msg{request} is 202-accepted with the exact ack an applied request
// gets, but no pending edge appears on B's side and B is never notified.
func TestBlockDrop_FriendRequestCreatesNoPendingEdge(t *testing.T) {
	ctx := context.Background()
	h := newEdgeHarness(t)
	h.mustFriend(t, "dev-b", "block", "dev-a")

	// Control ack: a genuinely-applied request (A→C) — the blocked ack must be
	// byte-identical.
	ctrlCode, ctrlBody := h.friendAction(t, "dev-a", "request", "dev-c")
	blkCode, blkBody := h.friendAction(t, "dev-a", "request", "dev-b")
	if blkCode != http.StatusAccepted || blkCode != ctrlCode || blkBody != ctrlBody {
		t.Fatalf("blocked request ack = %d %s, applied ack = %d %s — must be identical",
			blkCode, blkBody, ctrlCode, ctrlBody)
	}

	// No pending edge exists for the pair — authoritative read AND store.
	_, _, bEdges := h.friends(t, "dev-b")
	for _, e := range bEdges {
		if e.PeerID == "dev-a" && e.State != "blocked" {
			t.Fatalf("B's view gained a row from a blocked sender: %+v", e)
		}
		if e.State == "pending" {
			t.Fatalf("pending edge created despite block: %+v", e)
		}
	}
	if _, err := h.mem.FriendEdge(ctx, "dev-a", "dev-b"); err == nil {
		t.Fatal("a friends edge row exists for the blocked pair")
	}
	// A's own view shows no pending_out toward B (the request truly never
	// resolved), while the control request toward C is pending.
	_, _, aEdges := h.friends(t, "dev-a")
	for _, e := range aEdges {
		if e.PeerID == "dev-b" {
			t.Fatalf("A's view shows a row toward B despite the silent drop: %+v", e)
		}
	}
	// B was never notified: zero nudge events ever published to B.
	if n := h.nudgeReplay("dev-b"); n != 0 {
		t.Fatalf("B received %d nudge events for a dropped friend request, want 0", n)
	}
}

// ---- per-cert token-bucket ingress on POST /v1/outbox -----------------------

// TestOutboxRateLimit_PerCert: the per-cert token bucket throttles /v1/outbox
// ingress with 429 + Retry-After once one identity exceeds its budget, while a
// second identity stays unaffected (per-cert isolation).
func TestOutboxRateLimit_PerCert(t *testing.T) {
	mem, err := store.New()
	if err != nil {
		t.Fatal(err)
	}
	frozen := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	srv := New(Config{
		Store:     mem,
		AgentID:   HeaderAgentID,
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		RateLimit: RateConfig{PerMinute: 60, Burst: 20},
		Now:       func() time.Time { return frozen }, // no refill mid-test
	})
	ts := httptest.NewTLSServer(srv)
	t.Cleanup(ts.Close)

	post := func(dev string) *http.Response {
		req, _ := http.NewRequest("POST", ts.URL+"/v1/outbox", bytes.NewReader([]byte(`{}`)))
		req.Header.Set("X-Dev-ID", dev)
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	got429, retryAfter := 0, ""
	for i := 0; i < 25; i++ {
		resp := post("dev-flood")
		if resp.StatusCode == http.StatusTooManyRequests {
			got429++
			retryAfter = resp.Header.Get("Retry-After")
		}
		resp.Body.Close()
	}
	if got429 != 5 {
		t.Fatalf("429 count = %d after 25 posts against burst 20, want 5", got429)
	}
	if retryAfter == "" {
		t.Fatal("429 missing Retry-After")
	}
	resp := post("dev-calm")
	resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		t.Fatal("second identity throttled — bucket is not per-cert isolated")
	}
}

// ---- VAL-FRIEND-015/016: offboarding revoke route ---------------------------

// TestRevokeDev_PurgesRelationsAndDenylistsCerts: POST /v1/devs/{id}/revoke
// (capability-gated) denylists every serial issued to the dev and centrally
// purges its friend edges (both directions) and blocks rows (both roles);
// unknown devs 404; non-privileged principals are refused; the operation is
// idempotent.
func TestRevokeDev_PurgesRelationsAndDenylistsCerts(t *testing.T) {
	ctx := context.Background()
	h := newEdgeHarness(t)

	admin := func(role, method, path string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, h.ts.URL+path, nil)
		req.Header.Set("X-Dev-Role", role)
		req.Header.Set("X-Dev-Sub", "op-1")
		resp, err := h.ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	// World: dev-a enrolled with two serials (issue + renew), accepted with B,
	// pending toward C, blocker of E, blocked by D.
	if _, err := h.mem.CreateDev(ctx, store.Dev{DevID: "dev-a", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	for _, serial := range []string{"serial-a1", "serial-a2"} {
		if err := h.mem.PutCert(ctx, store.DeviceCert{Serial: serial, DevID: "dev-a"}); err != nil {
			t.Fatal(err)
		}
	}
	h.mustFriend(t, "dev-a", "request", "dev-b")
	h.mustFriend(t, "dev-b", "accept", "dev-a")
	h.mustFriend(t, "dev-a", "request", "dev-c")
	h.mustFriend(t, "dev-a", "block", "dev-e")
	h.mustFriend(t, "dev-d", "block", "dev-a")

	// Authorization gates.
	if code, _ := admin("", "POST", "/v1/devs/dev-a/revoke"); code != http.StatusUnauthorized {
		t.Fatalf("anon revoke = %d, want 401", code)
	}
	if code, _ := admin("Auditor", "POST", "/v1/devs/dev-a/revoke"); code != http.StatusForbidden {
		t.Fatalf("auditor revoke = %d, want 403", code)
	}
	if code, _ := admin("Owner", "POST", "/v1/devs/dev-ghost/revoke"); code != http.StatusNotFound {
		t.Fatalf("unknown dev revoke = %d, want 404", code)
	}

	code, body := admin("Owner", "POST", "/v1/devs/dev-a/revoke")
	if code != http.StatusOK {
		t.Fatalf("revoke = %d %s", code, body)
	}
	var rr struct {
		DevID          string `json:"dev_id"`
		SerialsRevoked int    `json:"serials_revoked"`
		EdgesPurged    int    `json:"edges_purged"`
		BlocksPurged   int    `json:"blocks_purged"`
	}
	if err := json.Unmarshal([]byte(body), &rr); err != nil {
		t.Fatal(err)
	}
	if rr.SerialsRevoked != 2 || rr.EdgesPurged != 2 || rr.BlocksPurged != 2 {
		t.Fatalf("revoke summary = %+v, want 2 serials / 2 edges / 2 blocks", rr)
	}

	// Every serial is denylisted (VAL-FRIEND-015 deny half).
	for _, serial := range []string{"serial-a1", "serial-a2"} {
		if deny, _ := h.mem.IsCertDenylisted(ctx, serial); !deny {
			t.Fatalf("serial %s not denylisted after revoke", serial)
		}
	}
	// No peer's authoritative read still shows dev-a (VAL-FRIEND-015).
	for _, dev := range []string{"dev-b", "dev-c", "dev-d", "dev-e"} {
		_, _, edges := h.friends(t, dev)
		for _, e := range edges {
			if e.PeerID == "dev-a" {
				t.Fatalf("%s still sees dev-a after offboarding: %+v", dev, e)
			}
		}
	}
	// Both block roles purged (VAL-FRIEND-016).
	if ok, _ := h.mem.IsBlocked(ctx, "dev-a", "dev-e"); ok {
		t.Fatal("blocker-role row (a→e) survived offboarding")
	}
	if ok, _ := h.mem.IsBlocked(ctx, "dev-d", "dev-a"); ok {
		t.Fatal("blocked-role row (d→a) survived offboarding")
	}
	// Lifecycle marker + idempotency.
	if d, err := h.mem.Dev(ctx, "dev-a"); err != nil || d.Status != "revoked" {
		t.Fatalf("dev status = %+v err=%v, want revoked", d, err)
	}
	code, body = admin("Owner", "POST", "/v1/devs/dev-a/revoke")
	if code != http.StatusOK || !strings.Contains(body, `"edges_purged":0`) {
		t.Fatalf("re-revoke = %d %s, want idempotent 200 with zero purges", code, body)
	}
}
