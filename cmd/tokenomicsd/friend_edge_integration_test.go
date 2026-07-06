package main

// Real-binary friend-EDGE transcript (RES-FRIEND items 3-5, W-FRIEND-EDGE):
// drives the built tokenomicsd over HTTPS through the authoritative
// GET /v1/friends edge read (VAL-FRIEND-014), block-privacy asymmetry
// (VAL-FRIEND-010), chat block-drop-at-ingress with the indistinguishable
// accept (VAL-FRIEND-011/012), block-drop-precedes-Transition
// (VAL-FRIEND-013), unblock-returns-to-stranger (VAL-FRIEND-009), and the
// revoke/offboard central purge + cert-serial denial (VAL-FRIEND-015/016) —
// with REAL enrolled identities: the revoked dev holds a genuine mTLS cert
// whose serial lands on the denylist, and a fresh handshake with it is
// refused at the TLS layer (denylistVerifier). The in-process twins live in
// internal/server/friends_edge_test.go and offboard_mtls_test.go.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"tokenomics/internal/enroll"
	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

func TestServerBinary_FriendEdgeSubstrate(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: builds and launches the real binary")
	}
	if runtime.GOOS == "windows" {
		t.Skip("process/signal semantics differ on windows")
	}
	ctx := context.Background()

	dir := t.TempDir()
	bin := filepath.Join(dir, "tokenomicsd")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	logFile, err := os.Create(filepath.Join(dir, "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()

	addr := freeAddr(t)
	cmd := exec.Command(bin, "--addr", addr, "--dev-auth",
		"--messages-db", filepath.Join(dir, "m.db"), "--drain-timeout", "5s")
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() { _ = cmd.Process.Kill() }()

	base := "https://" + addr
	client := tlsClient(0, 0)
	waitReady(t, client, base+"/v1/healthz")

	// ---- REAL enrolled identities (the revoke seam needs recorded serials) --
	pin := serverPin(t, addr)
	enrollDev := func(label string) *enroll.Identity {
		t.Helper()
		tok := mintToken(t, client, base, "Owner")
		id, err := enroll.Enroll(ctx, enroll.Options{ServerURL: base, Token: tok, PinSPKI: pin, Name: label})
		if err != nil {
			t.Fatalf("enroll %s: %v", label, err)
		}
		t.Logf("transcript: enrolled %s as %s", label, id.DevID)
		return id
	}
	idA, idB, idC := enrollDev("dev-A"), enrollDev("dev-B"), enrollDev("dev-C")
	A, B, C := idA.DevID, idB.DevID, idC.DevID

	// ---- transcript helpers over the header identity seam -------------------
	do := func(method, path, dev string, body []byte) (int, string) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequest(method, base+path, rdr)
		if err != nil {
			t.Fatal(err)
		}
		if dev != "" {
			req.Header.Set("X-Dev-ID", dev)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	postFriend := func(dev, action, peer string) (int, string) {
		t.Helper()
		frame := fmt.Sprintf(`{"schema_version":"1","action":%q,"peer":%q}`, action, peer)
		env, _ := json.Marshal(wire.Envelope{Kind: wire.KindFriendMsg, Body: json.RawMessage(frame)})
		code, body := do("POST", "/v1/outbox", dev, env)
		t.Logf("transcript: %s POST /v1/outbox friend-msg{%s→%s} -> %d %s", dev, action, peer, code, body)
		return code, body
	}
	mustFriend := func(dev, action, peer string) string {
		t.Helper()
		code, body := postFriend(dev, action, peer)
		if code != http.StatusAccepted {
			t.Fatalf("friend %s(%s→%s) = %d %s, want 202", action, dev, peer, code, body)
		}
		return body
	}
	friendsOf := func(dev string) (string, []wire.FriendEdge) {
		t.Helper()
		code, body := do("GET", "/v1/friends", dev, nil)
		if code != http.StatusOK {
			t.Fatalf("GET /v1/friends as %s = %d %s", dev, code, body)
		}
		var fr wire.FriendsResponse
		if err := json.Unmarshal([]byte(body), &fr); err != nil {
			t.Fatalf("friends body %q: %v", body, err)
		}
		t.Logf("transcript: %s GET /v1/friends -> 200 %s", dev, body)
		return body, fr.Edges
	}
	postChat := func(dev, thread, uuid, text string) (int, string) {
		t.Helper()
		msg := wire.Message{
			SchemaVersion: "1", ThreadID: thread, Kind: "chat",
			EnvelopeV: "1", Body: []byte(text), ClientUUID: uuid,
		}
		msgJSON, _ := json.Marshal(msg)
		env, _ := json.Marshal(wire.Envelope{SchemaVersion: "1", Kind: "chat", ID: uuid, Body: msgJSON})
		code, body := do("POST", "/v1/outbox", dev, env)
		t.Logf("transcript: %s POST /v1/outbox chat{thread:%s uuid:%s} -> %d %s", dev, thread, uuid, code, body)
		return code, body
	}
	inboxOf := func(dev string) []wire.Message {
		t.Helper()
		code, body := do("GET", "/v1/inbox?since=0", dev, nil)
		if code != http.StatusOK {
			t.Fatalf("inbox %s = %d %s", dev, code, body)
		}
		var ir wire.InboxResponse
		if err := json.Unmarshal([]byte(body), &ir); err != nil {
			t.Fatal(err)
		}
		t.Logf("transcript: %s GET /v1/inbox?since=0 -> 200 (%d messages)", dev, len(ir.Messages))
		return ir.Messages
	}

	// ---- Phase 1: request→accept visible in the authoritative read (014) ----
	reqAckControl := mustFriend(A, "request", B)
	if _, edges := friendsOf(A); len(edges) != 1 || edges[0].PeerID != B ||
		edges[0].State != "pending" || edges[0].RequestedBy != A {
		t.Fatalf("A after request = %+v, want [%s pending requested_by=%s]", edges, B, A)
	}
	if _, edges := friendsOf(B); len(edges) != 1 || edges[0].PeerID != A ||
		edges[0].State != "pending" || edges[0].RequestedBy != A {
		t.Fatalf("B after request = %+v (pending_in must be derivable from RequestedBy)", edges)
	}
	mustFriend(B, "accept", A)
	for _, dev := range []string{A, B} {
		if _, edges := friendsOf(dev); len(edges) != 1 || edges[0].State != "accepted" {
			t.Fatalf("%s after accept = %+v, want one accepted edge", dev, edges)
		}
	}

	// ---- Phase 2: block asymmetry (010) --------------------------------------
	mustFriend(B, "block", A)
	if _, edges := friendsOf(B); len(edges) != 1 || edges[0].PeerID != A || edges[0].State != "blocked" {
		t.Fatalf("blocker view = %+v, want [%s blocked]", edges, A)
	}
	if body, edges := friendsOf(A); len(edges) != 0 || strings.Contains(body, "blocked") || strings.Contains(body, B) {
		t.Fatalf("blocked party view leaks an oracle: %s", body)
	}

	// ---- Phase 3: chat block-drop + indistinguishable accept (011/012) ------
	threadAB := store.ThreadPeer(A, B)
	threadAC := store.ThreadPeer(A, C)
	normCode, normBody := postChat(A, threadAC, "cu-norm-1", "identical text")
	blkCode, blkBody := postChat(A, threadAB, "cu-blk-1", "identical text")
	if blkCode != normCode {
		t.Fatalf("status distinguishable: blocked=%d normal=%d", blkCode, normCode)
	}
	var normResp, blkResp map[string]any
	if err := json.Unmarshal([]byte(normBody), &normResp); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(blkBody), &blkResp); err != nil {
		t.Fatal(err)
	}
	if len(normResp) != len(blkResp) {
		t.Fatalf("body shape distinguishable: normal=%s blocked=%s", normBody, blkBody)
	}
	for k := range normResp {
		if _, ok := blkResp[k]; !ok {
			t.Fatalf("body keys distinguishable: normal=%s blocked=%s", normBody, blkBody)
		}
	}
	if seq, ok := blkResp["seq"].(float64); !ok || seq < 1 {
		t.Fatalf("blocked response carries no plausible seq: %s", blkBody)
	}
	if _, retryBody := postChat(A, threadAB, "cu-blk-1", "identical text"); retryBody != blkBody {
		t.Fatalf("retry distinguishable: %s vs %s", blkBody, retryBody)
	}
	// Never delivered across subsequent polls; no row for the thread at all.
	for i := 0; i < 2; i++ {
		for _, m := range inboxOf(B) {
			if m.ThreadID == threadAB {
				t.Fatalf("poll %d: blocked message reached B: %+v", i, m)
			}
		}
	}
	// Control: the unblocked C received A's identical send.
	msgs := inboxOf(C)
	if len(msgs) != 1 || msgs[0].From != A || msgs[0].ThreadID != threadAC {
		t.Fatalf("C inbox = %+v, want exactly A's control chat", msgs)
	}

	// ---- Phase 4: block-drop precedes Transition (013) -----------------------
	if code, body := postFriend(A, "request", B); code != http.StatusAccepted || body != reqAckControl {
		t.Fatalf("blocked friend-request ack = %d %s, want the identical 202 ack %s", code, body, reqAckControl)
	}
	if _, edges := friendsOf(B); len(edges) != 1 || edges[0].State != "blocked" {
		t.Fatalf("B gained a row from a blocked request: %+v", edges)
	}
	_, aEdges := friendsOf(A)
	for _, e := range aEdges {
		if e.PeerID == B {
			t.Fatalf("A shows a row toward B despite the silent drop: %+v", e)
		}
	}

	// ---- Phase 5: unblock returns the pair to stranger (009) -----------------
	mustFriend(B, "unblock", A)
	if body, edges := friendsOf(B); len(edges) != 0 {
		t.Fatalf("B after unblock = %s, want stranger (no rows)", body)
	}
	// The prior ACCEPTED friendship is never restored: accept without a fresh
	// request is rejected.
	if code, body := postFriend(B, "accept", A); code != http.StatusConflict {
		t.Fatalf("accept after unblock = %d %s, want 409 (fresh request required)", code, body)
	}
	// Fresh lifecycle works.
	mustFriend(A, "request", B)
	mustFriend(B, "accept", A)
	if _, edges := friendsOf(B); len(edges) != 1 || edges[0].State != "accepted" {
		t.Fatalf("fresh lifecycle failed: %+v", edges)
	}

	// ---- Phase 6: revoke/offboard purge + cert denial (015/016) --------------
	mustFriend(C, "block", A) // C→A: the contract's (C→D)-revoke-the-blocked case
	if _, edges := friendsOf(C); len(edges) != 1 || edges[0].PeerID != A || edges[0].State != "blocked" {
		t.Fatalf("C pre-revoke view = %+v, want exactly [%s blocked]", edges, A)
	}
	// Pre-revoke: A's REAL cert handshakes fine (healthz needs no identity).
	preClient := renewClient(t, idA)
	if resp, err := preClient.Get(base + "/v1/healthz"); err != nil {
		t.Fatalf("pre-revoke mTLS handshake failed: %v", err)
	} else {
		resp.Body.Close()
		t.Logf("transcript: pre-revoke mTLS GET /v1/healthz with %s's cert -> %d", A, resp.StatusCode)
	}

	req, _ := http.NewRequest("POST", base+"/v1/devs/"+A+"/revoke", nil)
	req.Header.Set("X-Dev-Role", "Owner")
	req.Header.Set("X-Dev-Sub", "owner-1")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	revokeBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	t.Logf("transcript: POST /v1/devs/%s/revoke -> %d %s", A, resp.StatusCode, bytes.TrimSpace(revokeBody))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke = %d %s", resp.StatusCode, revokeBody)
	}
	var rr struct {
		SerialsRevoked int `json:"serials_revoked"`
		EdgesPurged    int `json:"edges_purged"`
		BlocksPurged   int `json:"blocks_purged"`
	}
	if err := json.Unmarshal(revokeBody, &rr); err != nil {
		t.Fatal(err)
	}
	if rr.SerialsRevoked < 1 || rr.EdgesPurged < 1 || rr.BlocksPurged < 1 {
		t.Fatalf("revoke purged nothing: %s", revokeBody)
	}

	// No peer's authoritative read still shows A (015)…
	if body, edges := friendsOf(B); len(edges) != 0 {
		t.Fatalf("B still sees the revoked dev: %s", body)
	}
	// …and C's block row on A is centrally purged too (016).
	if body, edges := friendsOf(C); len(edges) != 0 {
		t.Fatalf("C's blocks/edges survived the offboarding purge: %s", body)
	}

	// The revoked serial is DENIED: a fresh handshake with A's cert is refused
	// at the TLS layer (denylistVerifier), before any route.
	postClient := renewClient(t, idA)
	if resp, err := postClient.Get(base + "/v1/healthz"); err == nil {
		resp.Body.Close()
		t.Fatalf("revoked cert still handshakes: %d", resp.StatusCode)
	} else {
		t.Logf("transcript: post-revoke mTLS handshake with %s's cert refused: %v", A, err)
	}
}
