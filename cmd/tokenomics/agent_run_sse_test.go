package main

// VAL-AGENT-RUN-001 — the resident `agent run` state machine closes the severed
// control loop (A2 dossier .deify/revamp-A2-agent-loop.md:37 architecture 1,
// loop-breaks B1-B5 :7-17). The integration test below drives the REAL loop
// (runLoop: the machine ENROLLED→SYNCING→APPLYING→REPORTING→IDLE(nudged)→
// RENEWING→READ-ONLY) against a stub control plane through one full convergence
// cycle and asserts, per the contract's Evidence clause:
//
//  1. a desired-changed SSE nudge (GET /v1/nudge) triggers a sync→apply — the
//     unified dispatch the old client dropped (it hardcoded "inbox",
//     msg_transport.go:146-218 pre-fix; server emitter nudge.go:138-165);
//  2. a reconcile report is auto-emitted after the apply: POST /v1/report
//     receives the apply-built cr2 whose .Reconcile brief the server's
//     report.go ingests (cr.Reconcile);
//  3. the freeze nudge transitions the device READ-ONLY (frozen-read-only edge;
//     the frozen tick applies nothing even though desired advanced).
//
// The interval is pinned to ONE HOUR, so within this test only an SSE nudge can
// wake a tick — arrival of the post-nudge reports within seconds IS the proof
// of nudge-driven dispatch, not interval polling.

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"tokenomics/internal/wire"
)

// waitOn receives one value from ch within d or fails the test.
//
// Under -race the deadline is scaled up. These waits are not perf assertions — they are
// liveness deadlines on a real end-to-end pipeline (agent loop → SSE nudge → apply →
// reconcile report), and the race detector's instrumentation inflates every step by
// roughly an order of magnitude. The uninstrumented 60s budget is generous; the same
// budget under -race on a busy box is a coin flip, and it flaked the push gate three
// times while passing in isolation. Scaling the clock keeps every assertion intact and
// makes the gate mean what it says (CLAUDE.md rule 10).
func waitOn[T any](t *testing.T, ch <-chan T, d time.Duration, what string) T {
	t.Helper()
	if raceDetectorOn {
		d *= 4
	}
	select {
	case v := <-ch:
		return v
	case <-time.After(d):
		t.Fatalf("timed out after %v waiting for %s", d, what)
		panic("unreachable")
	}
}

// TestDispatchAgentNudge_UnifiedTable pins the single dispatching client's
// reaction table over ALL nudge kinds: desired-changed/freeze/release wake a
// tick, inbox and unknown kinds are logged+acked without waking (forward
// tolerance, ADR-18), and a full wake channel never blocks (coalescing).
func TestDispatchAgentNudge_UnifiedTable(t *testing.T) {
	outF, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer outF.Close()
	wake := make(chan string, 8)

	for _, ev := range []string{wire.EventDesiredChanged, wire.EventFreeze, eventRelease} {
		dispatchAgentNudge(ev, wake, outF)
		select {
		case got := <-wake:
			if got != ev {
				t.Errorf("wake carried %q want %q", got, ev)
			}
		default:
			t.Errorf("%s nudge did not wake a tick", ev)
		}
	}

	dispatchAgentNudge(wire.EventInbox, wake, outF)
	dispatchAgentNudge("mystery-future-kind", wake, outF)
	select {
	case ev := <-wake:
		t.Errorf("non-tick nudge woke the loop: %q", ev)
	default:
	}

	b, _ := os.ReadFile(outF.Name())
	for _, want := range []string{
		wire.EventDesiredChanged, wire.EventFreeze, eventRelease,
		wire.EventInbox, "mystery-future-kind",
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no log+ack status line for nudge kind %q; out=%s", want, b)
		}
	}

	// Coalescing: a burst larger than the buffer must never block the SSE reader.
	done := make(chan struct{})
	go func() {
		for i := 0; i < 50; i++ {
			dispatchAgentNudge(wire.EventFreeze, wake, outF)
		}
		close(done)
	}()
	waitOn(t, done, 5*time.Second, "burst dispatch to a full wake channel")
}

// TestRunLoop_SSENudges_DriveConvergenceAndReadOnly is the background/
// integration evidence: one convergence cycle of the resident machine against a
// stub server (see the file header for the exact contract mapping).
func TestRunLoop_SSENudges_DriveConvergenceAndReadOnly(t *testing.T) {
	now := pinnedNow(t) // TOKENOMICS_NOW-pinned clock (freeze TTL is judged against it)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	stateDir, err := agentStateDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rootPub, _, subPub, subPriv := rootAndSub()
	writeTrust(t, stateDir, pinnedTrust(rootPub, subPub, 1), 1)

	// apply sees a deterministic catalog: both tools absent + desired:false ⇒
	// every unit below converges (exit 5, converged-from-cache).
	injectApplySnapshot(t, applyFixtureSnapshot(
		catEntry("run-sse-tool", false), catEntry("run-sse-tool-v3", false),
	))

	signUnit := func(version uint64, rev string, freeze *wire.FreezeRef, tools ...wire.ToolPolicy) wire.DesiredState {
		return mustSign(wire.DesiredState{
			SchemaVersion: "ds1", ConfigID: "cfg-run-sse", Rev: rev, Version: version,
			Policy: wire.Policy{Version: 2, Tools: tools},
			Freeze: freeze,
		}, "subkey-1", subPriv)
	}

	// ---- stub control plane -------------------------------------------------
	var mu sync.Mutex
	unit := signUnit(2, "r2", nil, wire.ToolPolicy{ID: "run-sse-tool", Desired: boolPtr(false)})
	setUnit := func(u wire.DesiredState) { mu.Lock(); unit = u; mu.Unlock() }

	reports := make(chan map[string]any, 8) // decoded cr2 bodies POSTed to /v1/report
	subscribed := make(chan struct{}, 8)    // SSE handler entered
	nudges := make(chan string, 8)          // test → SSE stream event names

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/desired", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		u := unit
		mu.Unlock()
		etag := fmt.Sprintf("v%d", u.Version)
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"desired": u, "etag": etag})
	})
	mux.HandleFunc("/v1/report", func(w http.ResponseWriter, r *http.Request) {
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Errorf("report body not gzip: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var sub struct {
			Report json.RawMessage `json:"report"`
		}
		if err := json.NewDecoder(zr).Decode(&sub); err != nil {
			t.Errorf("report submission decode: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var cr map[string]any
		_ = json.Unmarshal(sub.Report, &cr)
		reports <- cr
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/v1/nudge", func(w http.ResponseWriter, r *http.Request) {
		fl, ok := w.(http.Flusher)
		if !ok {
			t.Error("stub server: no flusher")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, ": connected\n\n")
		fl.Flush()
		select {
		case subscribed <- struct{}{}:
		default:
		}
		id := 0
		for {
			select {
			case <-r.Context().Done():
				return
			case ev := <-nudges:
				id++
				fmt.Fprintf(w, "id: %d\nevent: %s\ndata: {}\n\n", id, ev)
				fl.Flush()
			}
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// ---- the resident loop, driven for real ---------------------------------
	// stdout is a drained pipe (loop + SSE dispatcher both write status lines).
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	var outMu sync.Mutex
	var outBuf strings.Builder
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		buf := make([]byte, 4096)
		for {
			n, rerr := outR.Read(buf)
			if n > 0 {
				outMu.Lock()
				outBuf.Write(buf[:n])
				outMu.Unlock()
			}
			if rerr != nil {
				return
			}
		}
	}()
	errF, err := os.CreateTemp(t.TempDir(), "err")
	if err != nil {
		t.Fatal(err)
	}
	defer errF.Close()

	ctx, cancel := context.WithCancel(context.Background())
	loopDone := make(chan struct{})
	go func() {
		defer close(loopDone)
		runLoop(ctx, runCfg{
			server: srv.URL, stateDir: stateDir, devID: "dev-run-sse",
			interval: time.Hour, // only a nudge can wake a tick inside this test
		}, outW, errF)
	}()
	stopLoop := func() {
		cancel()
		<-loopDone
		_ = outW.Close()
		<-drained
	}
	defer stopLoop()

	// ---- baseline tick: sync v2 → apply → auto reconcile report -------------
	rep1 := waitOn(t, reports, 60*time.Second, "baseline reconcile report (v2 apply)")
	rec1, _ := rep1["reconcile"].(map[string]any)
	if rec1 == nil {
		t.Fatalf("baseline report carries no reconcile brief (cr.Reconcile): %v", rep1)
	}
	if rec1["converged"] != true || rec1["from_cache"] != true {
		t.Fatalf("baseline reconcile not converged-from-cache: %v", rec1)
	}

	waitOn(t, subscribed, 15*time.Second, "SSE nudge subscription")

	// ---- desired-changed nudge → sync→apply → reconcile report --------------
	setUnit(signUnit(
		3, "r3", nil,
		wire.ToolPolicy{ID: "run-sse-tool", Desired: boolPtr(false)},
		wire.ToolPolicy{ID: "run-sse-tool-v3", Desired: boolPtr(false)},
	))
	nudges <- wire.EventDesiredChanged

	rep2 := waitOn(t, reports, 60*time.Second, "nudge-driven reconcile report (v3 apply)")
	rec2, _ := rep2["reconcile"].(map[string]any)
	if rec2 == nil {
		t.Fatalf("nudge-driven report carries no reconcile brief: %v", rep2)
	}
	if rec2["converged"] != true {
		t.Fatalf("nudge-driven reconcile not converged: %v", rec2)
	}
	raw2, _ := json.Marshal(rep2)
	if !strings.Contains(string(raw2), "run-sse-tool-v3") {
		t.Fatalf("nudge-driven report does not reflect the NEW v3 unit (sync did not precede apply): %s", raw2)
	}

	// ---- freeze nudge → READ-ONLY --------------------------------------------
	setUnit(signUnit(
		4, "r4", freezeRef(now, "fz-run-sse", time.Hour),
		wire.ToolPolicy{ID: "run-sse-tool", Desired: boolPtr(false)},
	))
	nudges <- wire.EventFreeze

	// The freeze EDGE pushes exactly one report (visibility), with no reconcile
	// brief — the frozen tick must not have applied v4 even though the desired
	// version advanced past lastApplied.
	rep3 := waitOn(t, reports, 60*time.Second, "freeze-edge report push")
	if rc, _ := rep3["reconcile"].(map[string]any); rc != nil {
		t.Errorf("freeze-edge report carries a reconcile brief — the READ-ONLY tick applied: %v", rc)
	}
	select {
	case extra := <-reports:
		if rc, _ := extra["reconcile"].(map[string]any); rc != nil {
			t.Errorf("frozen tick emitted a reconcile report (apply ran while READ-ONLY): %v", extra)
		}
	case <-time.After(2 * time.Second):
	}

	stopLoop()

	outMu.Lock()
	out := outBuf.String()
	outMu.Unlock()
	for _, want := range []string{
		`"code":"nudge"`,            // the dispatcher logged nudges
		`"event":"desired-changed"`, // …including the desired-changed kind
		`"event":"freeze"`,          // …and the freeze kind
		`"code":"frozen-read-only"`, // the READ-ONLY transition edge
	} {
		if !strings.Contains(out, want) {
			t.Errorf("loop stdout missing %s\n--- stdout ---\n%s", want, out)
		}
	}
}
