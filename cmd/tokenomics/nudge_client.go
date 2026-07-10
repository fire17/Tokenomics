package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"tokenomics/internal/wire"
)

// eventRelease mirrors the server's EventRelease name ("release",
// internal/server/sse.go) — a ROOT-signed release pointer was published to
// desired state. It is a local mirror, not an import: internal/wire stays the
// frozen stdlib leaf (its sseEvents set is contract-pinned) and cmd never links
// the server package, matching the friends/social mirrors-not-imports precedent.
const eventRelease = "release"

// subscribeNudges is THE single dispatching SSE client for GET /v1/nudge
// (A2 dossier architecture 2: "unified nudge taxonomy + single dispatching SSE
// client"). It opens one text/event-stream request over the caller's transport
// (pinned mTLS when enrolled; the --dev-auth seam otherwise), parses SSE frames
// (id/event/data lines, blank-line dispatch, ":" keep-alives — the
// wire.SSEFrame.Encode shape), and hands EVERY complete frame to onEvent. The
// POLICY of what each nudge kind means lives in the caller's handler — the msg
// Syncer forwards inbox hints (msgTransport.Nudge), the resident `agent run`
// loop wakes ticks (dispatchAgentNudge) — so there is exactly one SSE parse
// path and N dispatchers, never N clients (closes A2 loop-break B2: the old
// client hardcoded "inbox" and dropped desired-changed on the floor).
//
// lastEventID (when non-empty) rides the Last-Event-ID header so a resubscribe
// replays only missed events; the returned id is the last one seen, feeding the
// next call. The error is nil on a clean server-side close (drain — caller
// resubscribes), ctx.Err() on cancellation, and a describing error otherwise
// (including a 503 poll_fallback — the pull path stays authoritative, RES-16).
func subscribeNudges(ctx context.Context, client *http.Client, base, devID, lastEventID string, onEvent func(event, id string, data []byte)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/nudge", nil)
	if err != nil {
		return lastEventID, err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	if devID != "" {
		req.Header.Set("X-Dev-ID", devID)
	}

	// The stream must outlive the client's per-request Timeout (which caps the
	// WHOLE response, body included) — clone the client with the same pinned
	// transport and no timeout; lifetime is governed by ctx.
	stream := *client
	stream.Timeout = 0
	res, err := stream.Do(req)
	if err != nil {
		return lastEventID, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return lastEventID, fmt.Errorf("nudge returned %s: %s", res.Status, strings.TrimSpace(string(b)))
	}

	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	var event, id string
	var data []string
	last := lastEventID
	dispatch := func() {
		if event == "" && id == "" && data == nil {
			return // stray blank line between frames
		}
		if id != "" {
			last = id
		}
		onEvent(event, id, []byte(strings.Join(data, "\n")))
		event, id, data = "", "", nil
	}
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			dispatch()
		case strings.HasPrefix(line, ":"):
			// comment/keep-alive
		case strings.HasPrefix(line, "id: "):
			id = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = append(data, strings.TrimPrefix(line, "data: "))
		}
	}
	if ctx.Err() != nil {
		return last, ctx.Err()
	}
	if err := sc.Err(); err != nil {
		return last, fmt.Errorf("nudge stream: %w", err)
	}
	return last, nil // clean server-side close (drain); caller resubscribes
}

// dispatchAgentNudge is the resident run-loop's handler for the single SSE
// client — the unified reaction table over ALL nudge kinds (A2 architecture 2):
//
//	desired-changed → wake a tick (sync→apply — NOT inbox-only dispatch)
//	freeze          → wake a tick (sync pulls the FreezeRef; the freeze gate
//	                  puts the tick READ-ONLY)
//	release         → wake a tick (sync pulls DesiredState.Release; the tick's
//	                  release-drift dispatch converges the binary)
//	inbox           → log+ack only: device messaging delivery stays with the
//	                  authoritative msg pull path (RES-16); the control loop
//	                  never double-drains a peer's inbox
//	anything else   → log+ack (forward tolerance, ADR-18: an unknown event
//	                  name from a newer server must never wedge the loop)
//
// Wakes are non-blocking sends into a small buffered channel: a burst of nudges
// coalesces into one already-pending tick (the tick re-reads the full desired
// state anyway, so nothing is lost).
func dispatchAgentNudge(event string, wake chan<- string, stdout *os.File) {
	switch event {
	case wire.EventDesiredChanged, wire.EventFreeze, eventRelease:
		printSyncStatus(stdout, map[string]any{"code": "nudge", "event": event})
		select {
		case wake <- event:
		default: // a tick is already pending — coalesce
		}
	case wire.EventInbox:
		printSyncStatus(stdout, map[string]any{"code": "nudge", "event": event, "action": "ack"})
	default:
		printSyncStatus(stdout, map[string]any{"code": "nudge", "event": event, "known": false})
	}
}

// nudgeLoop keeps one SSE subscription alive for the resident loop, redialing
// with capped exponential backoff (1s→30s, reset on a clean drain) and resuming
// from the last seen event id. A transport/identity CONFIG error ends the loop
// (the interval ticks keep the device converging — SSE is latency sugar, the
// poll path is authoritative); transient stream drops just redial.
func nudgeLoop(ctx context.Context, cfg runCfg, wake chan<- string, stdout *os.File) {
	backoff := time.Second
	var lastID string
	for ctx.Err() == nil {
		client, err := agentClient(cfg.stateDir, cfg.insecure, 15*time.Second)
		if err != nil {
			printSyncStatus(stdout, map[string]any{"code": "nudge-error", "reason": err.Error(), "sse": false})
			return
		}
		id, serr := subscribeNudges(ctx, client, cfg.server, cfg.devID, lastID, func(event, _ string, _ []byte) {
			dispatchAgentNudge(event, wake, stdout)
		})
		if id != "" {
			lastID = id
		}
		if ctx.Err() != nil {
			return
		}
		if serr == nil {
			backoff = time.Second // clean drain — resubscribe promptly
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}
