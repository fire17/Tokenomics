package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"tokenomics/internal/core/msg"
)

// TestMsgE2E_ChatDeliveryLatencyP95 is the VAL-QUEUE-010 proof: an online
// resident-mode chat delivery (send → visible to the peer) completes in under
// 500 ms p95 END-TO-END over the REAL spine transport against the REAL server
// binary (DESIGN §13 headline budget, P5). No fakes anywhere on the path:
//
//	storeA.Enqueue → Syncer.Tick → msgTransport.Push (HTTPS POST /v1/outbox)
//	→ tokenomicsd assigns seq + publishes the SSE "inbox" nudge
//	→ peer B's resident Syncer.Run (real SSE GET /v1/nudge) → OnInbox
//	→ msgTransport.Pull (HTTPS GET /v1/inbox?since=N) → storeB.Ingest.
//
// The measured latency spans the user's send action (Enqueue + the send-path
// sync tick) until the message is present in the peer's local store — the
// "visible to the peer" moment. The tick's trailing pull rides inside the
// window, so the measurement is conservative (real UX would render sooner).
//
// NOTE: a heavily loaded box can flake a timing budget; rerun before believing
// a failure (project memory: perf assertions under parallel agent load).
func TestMsgE2E_ChatDeliveryLatencyP95(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: builds and launches the real server binary")
	}
	if os.Getenv("GITHUB_ACTIONS") != "" {
		t.Skip("real-binary latency p95 budget flakes on shared CI runners; enforced locally + pre-push (make ci)")
	}

	// ---- real spine server binary ------------------------------------------
	bin := buildDaemonBin(t)
	addr := transportFreeAddr(t)
	msgDB := filepath.Join(t.TempDir(), "messages.db")
	daemon := exec.Command(bin, "--addr", addr, "--dev-auth", "--messages-db", msgDB)
	daemon.Stderr = os.Stderr
	if err := daemon.Start(); err != nil {
		t.Fatalf("start daemon: %v", err)
	}
	t.Cleanup(func() { _ = daemon.Process.Kill(); _, _ = daemon.Process.Wait() })
	transportWaitReady(t, addr)
	base := "https://" + addr

	// The dev-auth seam still rides the server's real TLS1.3 listener; identity
	// is the X-Dev-ID header (SEAM-AUTH), so no client-cert PKI is provisioned.
	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13},
		},
	}

	// ---- two real agents, each a store + the real spine transport ----------
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	storeA, err := msg.OpenStore("msgq-e2e-a.ndjson")
	if err != nil {
		t.Fatal(err)
	}
	storeB, err := msg.OpenStore("msgq-e2e-b.ndjson")
	if err != nil {
		t.Fatal(err)
	}
	trA := newMsgTransport(client, base, "dev-a")
	trB := newMsgTransport(client, base, "dev-b")
	syncA := msg.NewSyncer(storeA, trA)
	syncB := msg.NewSyncer(storeB, trB)

	// Peer B runs RESIDENT: the Run loop owns the real SSE nudge subscription
	// (event-driven primary) and the jittered poll fallback (VAL-QUEUE-007/008).
	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- syncB.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-runDone:
		case <-time.After(10 * time.Second):
			t.Error("resident Run loop did not exit after cancel")
		}
	})

	thread := msg.PeerThread("dev-a", "dev-b")
	chat := func(text string) msg.Message {
		body, _ := json.Marshal(msg.SealedBody{Text: text})
		return msg.Message{ThreadID: thread, From: "dev-a", Kind: "chat", Body: body}
	}
	bCount := func() int { return len(storeB.InboxSince(thread, 0)) }

	// ---- warm-up: prove B's SSE stream is live before sampling -------------
	// The first send races B's nudge subscription (a nudge published before the
	// stream is up is lost; only the generous poll fallback would recover it).
	// Re-pushing the SAME client UUID is safe — the server dedupes to the same
	// seq (RES-11c) and re-publishes the nudge — so retry until B sees it.
	ping := chat("warmup")
	ping.SchemaVersion = "1"
	ping.EnvelopeV = "1"
	ping.ClientUUID = "e2e-warmup-ping-0001"
	ping.At = time.Now().UTC()
	warm := false
	for attempt := 0; attempt < 40 && !warm; attempt++ {
		if _, err := trA.Push(ctx, []msg.Message{ping}); err != nil {
			t.Logf("warmup push attempt %d: %v", attempt, err)
		}
		deadline := time.Now().Add(500 * time.Millisecond)
		for time.Now().Before(deadline) {
			if bCount() >= 1 {
				warm = true
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
	if !warm {
		t.Fatal("peer B never received the warmup message — SSE nudge path is down")
	}

	// ---- timed run: repeated sends, send → visible-to-peer ------------------
	// Sends are paced at real chat cadence: the spine's per-dev token bucket is
	// 60 req/min with burst 20 (VAL-SEC-017), and one send tick costs the
	// sender two requests (POST /v1/outbox + GET /v1/inbox), so a sustained
	// period ≥ 2 s keeps the bucket full. The budget under test is per-message
	// delivery LATENCY, not the limiter's throughput ceiling.
	const (
		samples    = 30
		sendPeriod = 2200 * time.Millisecond
	)
	latencies := make([]time.Duration, 0, samples)
	for i := 1; i <= samples; i++ {
		want := 1 + i // warmup + i measured messages visible at B
		start := time.Now()
		if _, err := storeA.Enqueue(chat(fmt.Sprintf("e2e message %d", i))); err != nil {
			t.Fatalf("enqueue %d: %v", i, err)
		}
		if err := syncA.Tick(ctx); err != nil {
			t.Fatalf("send tick %d: %v", i, err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for bCount() < want {
			if time.Now().After(deadline) {
				t.Fatalf("message %d never became visible to the peer (B holds %d/%d)", i, bCount(), want)
			}
			time.Sleep(500 * time.Microsecond)
		}
		elapsed := time.Since(start)
		latencies = append(latencies, elapsed)
		if i < samples && elapsed < sendPeriod {
			time.Sleep(sendPeriod - elapsed)
		}
	}

	// ---- report + assert the DESIGN §13 headline budget ---------------------
	sorted := append([]time.Duration(nil), latencies...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	p50 := sorted[len(sorted)/2]
	p95 := sorted[(len(sorted)*95)/100]
	max := sorted[len(sorted)-1]
	t.Logf("send→visible over the real spine: %d messages, p50=%v p95=%v max=%v (budget p95 < 500ms)", samples, p50, p95, max)
	if p95 >= 500*time.Millisecond {
		t.Errorf("chat delivery p95 = %v, budget < 500ms (VAL-QUEUE-010; rerun under load before believing)", p95)
	}

	// The drained outbox and the peer store agree end-to-end: every send was
	// acked out of A's outbox and landed exactly once at B (no dup, no loss).
	if got := len(storeA.Outbox()); got != 0 {
		t.Errorf("sender outbox holds %d records after the run, want 0 (drained)", got)
	}
	if got := bCount(); got != 1+samples {
		t.Errorf("peer thread holds %d messages, want %d (exactly-once visibility)", got, 1+samples)
	}
}
