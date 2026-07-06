package main

// Real-binary per-cert token-bucket transcript (W-FRIEND-EDGE ingress guard;
// VAL-SEC-017 companion evidence): the built tokenomicsd wires
// server.DefaultAgentRate (60/min, burst 20) keyed on the mTLS client-cert
// serial, so one cert exhausting its budget at POST /v1/outbox earns 429 +
// Retry-After while a SECOND cert — presenting the very same X-Dev-ID header —
// stays unthrottled. Same header + different certs isolates the keying
// variable: the bucket follows the certificate, not the claimed identity. The
// frozen-clock arithmetic twin (exactly 5 of 25 denied against burst 20) is
// internal/server/friends_edge_test.go TestOutboxRateLimit_PerCert.

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"tokenomics/internal/ca"
	"tokenomics/internal/enroll"
	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

func TestServerBinary_PerCertTokenBucket(t *testing.T) {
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
	admin := tlsClient(0, 0)
	waitReady(t, admin, base+"/v1/healthz")

	// Two REAL enrolled certs; both will claim the same header identity below.
	pin := serverPin(t, addr)
	enrollDev := func(label string) *enroll.Identity {
		t.Helper()
		tok := mintToken(t, admin, base, "Owner")
		id, err := enroll.Enroll(ctx, enroll.Options{ServerURL: base, Token: tok, PinSPKI: pin, Name: label})
		if err != nil {
			t.Fatalf("enroll %s: %v", label, err)
		}
		return id
	}
	idFlood, idCalm := enrollDev("rate-flood"), enrollDev("rate-calm")
	serialOf := func(id *enroll.Identity) string {
		t.Helper()
		block, _ := pem.Decode(id.CertPEM)
		if block == nil {
			t.Fatal("identity cert PEM has no block")
		}
		leaf, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		return ca.SerialHex(leaf)
	}
	floodSerial, calmSerial := serialOf(idFlood), serialOf(idCalm)
	if floodSerial == calmSerial {
		t.Fatal("test premise broken: both certs share a serial")
	}
	floodClient, calmClient := renewClient(t, idFlood), renewClient(t, idCalm)

	// Valid chat ingress: the throttle must engage on real accepted traffic,
	// not on rejects. Both certs post as the SAME claimed dev.
	const claimedDev = "dev-rate-transcript"
	thread := store.ThreadPeer(claimedDev, "dev-rate-peer")
	post := func(c *http.Client, uuid string) (int, http.Header, string) {
		t.Helper()
		msg := wire.Message{
			SchemaVersion: "1", ThreadID: thread, Kind: "chat",
			EnvelopeV: "1", Body: []byte(`"tick"`), ClientUUID: uuid,
		}
		msgJSON, _ := json.Marshal(msg)
		env, _ := json.Marshal(wire.Envelope{SchemaVersion: "1", Kind: "chat", ID: uuid, Body: msgJSON})
		req, err := http.NewRequest("POST", base+"/v1/outbox", bytes.NewReader(env))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Dev-ID", claimedDev)
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.Do(req)
		if err != nil {
			t.Fatalf("POST /v1/outbox: %v", err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header, string(b)
	}

	// A full bucket serves the first send normally.
	code, _, body := post(floodClient, "rl-0")
	t.Logf("transcript: cert %s POST /v1/outbox #0 -> %d %s", floodSerial, code, body)
	if code != http.StatusOK {
		t.Fatalf("first send from a fresh cert = %d %s, want 200 (bucket starts full)", code, body)
	}

	// Flood until the bucket empties. Burst is 20 with 1 token/s refill, so the
	// deny arrives around request ~21; the cap only guards a broken limiter.
	var deniedAt int
	var deniedHdr http.Header
	for i := 1; i <= 100; i++ {
		code, hdr, body := post(floodClient, fmt.Sprintf("rl-%d", i))
		if code == http.StatusTooManyRequests {
			deniedAt, deniedHdr = i, hdr
			t.Logf("transcript: cert %s POST /v1/outbox #%d -> 429 %s (Retry-After: %s)",
				floodSerial, i, body, hdr.Get("Retry-After"))
			break
		}
		if code != http.StatusOK {
			t.Fatalf("flood send #%d = %d %s, want 200 until the bucket empties", i, code, body)
		}
	}
	if deniedAt == 0 {
		t.Fatal("token bucket never throttled 100 rapid sends against burst 20")
	}
	ra, err := strconv.Atoi(deniedHdr.Get("Retry-After"))
	if err != nil || ra < 1 {
		t.Fatalf("429 Retry-After = %q, want a positive whole-second hint", deniedHdr.Get("Retry-After"))
	}

	// Per-cert isolation: the OTHER cert — same claimed dev header — is served
	// immediately while the flooding cert sits throttled.
	code, _, body = post(calmClient, "rl-calm-0")
	t.Logf("transcript: cert %s (same X-Dev-ID) POST /v1/outbox -> %d %s", calmSerial, code, body)
	if code != http.StatusOK {
		t.Fatalf("calm cert = %d %s, want 200 — the bucket must key on the cert serial, not the claimed dev", code, body)
	}
}
