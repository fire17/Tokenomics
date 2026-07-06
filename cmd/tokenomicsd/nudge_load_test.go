package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// TestServerBinary_NudgeSoftCap_RSS is the VAL-PROTO-003 load probe against the
// REAL binary: it opens the 2000-stream soft cap of concurrent /v1/nudge SSE
// streams and asserts (a) the SERVER's incremental RSS stays under 200MB and (b)
// the over-cap (2001st) client receives the poll-fallback signal. Running the
// server as a separate process isolates the server-side memory (the in-process
// server_test harness can only bound client+server combined).
func TestServerBinary_NudgeSoftCap_RSS(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: launches the real binary and opens 2000 SSE streams")
	}
	if runtime.GOOS == "windows" {
		t.Skip("RSS/SIGTERM semantics differ on windows")
	}

	dir := t.TempDir()
	bin := filepath.Join(dir, "tokenomicsd")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	addr := freeAddr(t)
	// --dev-auth → agent identity via the X-Dev-ID header (no client-cert PKI
	// needed to exercise the transport; the cap logic is identical).
	cmd := exec.Command(bin, "--addr", addr, "--dev-auth",
		"--messages-db", filepath.Join(dir, "m.db"), "--drain-timeout", "10s")
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
		}
	}()

	base := "https://" + addr

	// HTTP/1.1 client (own connection per stream) that trusts the self-signed dev
	// cert; a shared TLS session cache keeps repeat handshakes cheap.
	h1 := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true,
				ClientSessionCache: tls.NewLRUClientSessionCache(4096),
				NextProtos:         []string{"http/1.1"},
			},
			TLSNextProto:        map[string]func(string, *tls.Conn) http.RoundTripper{},
			MaxConnsPerHost:     0,
			MaxIdleConnsPerHost: 4096,
		},
	}
	waitReady(t, h1, base+"/v1/healthz")

	baseRSS, ok := processRSSKB(cmd.Process.Pid)
	if !ok {
		t.Skip("RSS probe unavailable on this platform")
	}

	const target = 2000 // server.MaxNudgeStreams

	// One shared context tears down every held-open stream at the end.
	ctx, cancelAll := context.WithCancel(context.Background())
	defer cancelAll()

	var wg sync.WaitGroup
	established := make(chan struct{}, target)
	dialing := make(chan struct{}, 96) // bound in-flight dials < somaxconn

	for i := 0; i < target; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			dialing <- struct{}{}
			req, _ := http.NewRequestWithContext(ctx, "GET", base+"/v1/nudge", nil)
			req.Header.Set("X-Dev-ID", "dev-load")
			resp, err := h1.Do(req)
			if err != nil || resp.StatusCode != http.StatusOK {
				if resp != nil {
					resp.Body.Close()
				}
				<-dialing
				return
			}
			br := bufio.NewReader(resp.Body)
			if _, err := br.ReadString('\n'); err != nil { // ": connected"
				resp.Body.Close()
				<-dialing
				return
			}
			<-dialing
			established <- struct{}{}
			<-ctx.Done()
			resp.Body.Close()
		}()
	}

	deadline := time.After(90 * time.Second)
	for got := 0; got < target; got++ {
		select {
		case <-established:
		case <-deadline:
			cancelAll()
			wg.Wait()
			t.Fatalf("only %d/%d streams established", got, target)
		}
	}

	// Server-side incremental RSS < 200MB.
	afterRSS, _ := processRSSKB(cmd.Process.Pid)
	incMB := float64(afterRSS-baseRSS) / 1024
	t.Logf("server incremental RSS for %d streams = %.1f MB (base %.1f MB)", target, incMB, float64(baseRSS)/1024)
	if incMB >= 200 {
		cancelAll()
		wg.Wait()
		t.Fatalf("server incremental RSS = %.1f MB, want < 200MB", incMB)
	}

	// Over-cap client gets the poll-fallback signal (2001st concurrent stream).
	overReq, _ := http.NewRequest("GET", base+"/v1/nudge", nil)
	overReq.Header.Set("X-Dev-ID", "dev-over")
	overResp, err := h1.Do(overReq)
	if err != nil {
		cancelAll()
		wg.Wait()
		t.Fatalf("over-cap GET: %v", err)
	}
	defer overResp.Body.Close()
	if overResp.StatusCode != http.StatusServiceUnavailable {
		cancelAll()
		wg.Wait()
		t.Fatalf("over-cap status = %d, want 503", overResp.StatusCode)
	}
	if overResp.Header.Get("Retry-After") == "" {
		cancelAll()
		wg.Wait()
		t.Fatal("over-cap missing Retry-After")
	}
	var body map[string]any
	_ = json.NewDecoder(overResp.Body).Decode(&body)
	if body["error"] != "poll_fallback" {
		cancelAll()
		wg.Wait()
		t.Fatalf("over-cap error = %v, want poll_fallback", body["error"])
	}
	t.Logf("over-cap client got 503 poll_fallback, Retry-After=%s", overResp.Header.Get("Retry-After"))

	cancelAll()
	wg.Wait()
}
