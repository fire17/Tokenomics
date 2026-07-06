package main

// Real-binary friend-control transcript (RES-FRIEND): drives the built
// tokenomicsd over HTTPS through the full request→accept→unfriend lifecycle and
// the unknown-schema log+ack, proving the edge mutates SERVER-SIDE purely from
// the observable response-code progression (a 202 that did not mutate would
// make the next step's code impossible), that no chat row is ever created
// (authoritative /v1/inbox pull), and that the actor binds to the authenticated
// identity, not to client-supplied claims (VAL-FRIEND-001/004/005/006/007
// real-binary surface; the in-process mTLS twin lives in
// internal/server/friends_mtls_test.go).

import (
	"bytes"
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
)

func TestServerBinary_FriendControl(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: builds and launches the real binary")
	}
	if runtime.GOOS == "windows" {
		t.Skip("process/signal semantics differ on windows")
	}

	dir := t.TempDir()
	bin := filepath.Join(dir, "tokenomicsd")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	logPath := filepath.Join(dir, "server.log")
	logFile, err := os.Create(logPath)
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

	post := func(dev, claimedDev, schema, action, peer string) (int, string) {
		t.Helper()
		frame := fmt.Sprintf(`{"schema_version":%q,"action":%q,"peer":%q}`, schema, action, peer)
		env, err := json.Marshal(map[string]any{
			"kind": "friend-msg", "dev_id": claimedDev, "body": json.RawMessage(frame),
		})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest("POST", base+"/v1/outbox", bytes.NewReader(env))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Dev-ID", dev)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST /v1/outbox: %v", err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		t.Logf("transcript: dev=%s POST /v1/outbox friend-msg{schema:%s action:%s peer:%s claimed:%q} -> %d %s",
			dev, schema, action, peer, claimedDev, resp.StatusCode, bytes.TrimSpace(b))
		return resp.StatusCode, string(b)
	}
	step := func(wantCode int, dev, claimedDev, schema, action, peer string) {
		t.Helper()
		if code, body := post(dev, claimedDev, schema, action, peer); code != wantCode {
			t.Fatalf("%s %s→%s = %d %s, want %d", action, dev, peer, code, body, wantCode)
		}
	}

	// Stranger state: accept is illegal (nothing pending) → the Transition table
	// refuses server-side with no partial write.
	step(409, "dev-a", "", "1", "accept", "dev-b")

	// Request — the envelope claims another sender; only the authenticated
	// identity may key the edge.
	step(202, "dev-a", "dev-mallory", "1", "request", "dev-b")
	// Re-request → 409: the FIRST call mutated the edge server-side (pending_out).
	step(409, "dev-a", "", "1", "request", "dev-b")

	// devB CAN accept → the pending edge is attributed to dev-a's authenticated
	// identity, not the claimed dev-mallory (else devB would have no request).
	step(202, "dev-b", "", "1", "accept", "dev-a")
	// Re-accept → 409: state advanced to accepted.
	step(409, "dev-b", "", "1", "accept", "dev-a")

	// Unfriend → edge dropped; a second unfriend has nothing to drop.
	step(202, "dev-a", "", "1", "unfriend", "dev-b")
	step(409, "dev-a", "", "1", "unfriend", "dev-b")

	// Unknown schema_version: the NORMAL accepted response, logged, no mutation —
	// proven by the fresh request that follows (a mutation would have made it 409).
	step(202, "dev-a", "", "99", "request", "dev-b")
	step(202, "dev-a", "", "1", "request", "dev-b")

	// No chat/inbox row was created on any thread by any of the above: the
	// authoritative pull is empty for both devs.
	for _, dev := range []string{"dev-a", "dev-b"} {
		req, _ := http.NewRequest("GET", base+"/v1/inbox?since=0", nil)
		req.Header.Set("X-Dev-ID", dev)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var inbox struct {
			Messages []json.RawMessage `json:"messages"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&inbox); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		t.Logf("transcript: dev=%s GET /v1/inbox?since=0 -> %d messages=%d", dev, resp.StatusCode, len(inbox.Messages))
		if len(inbox.Messages) != 0 {
			t.Fatalf("%s inbox holds %d rows after friend-control traffic, want 0", dev, len(inbox.Messages))
		}
	}

	// The structured server log recorded the unknown schema_version (JSON slog).
	logs, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(logs), "unknown FriendControl schema_version") ||
		!strings.Contains(string(logs), `"schema_version":"99"`) {
		t.Fatalf("server log missing structured unknown-schema record:\n%s", logs)
	}
}
