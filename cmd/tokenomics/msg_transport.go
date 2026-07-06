package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/wire"
)

// msgTransport is the injected spine implementation of msg.Transport
// (DESIGN §11, VAL-QUEUE-001/005/006/010): HTTPS over the shared agent client
// (pinned mTLS when enrolled — agentClient — or the --dev-auth X-Dev-ID
// header stand-in) against the transport routes POST /v1/outbox,
// GET /v1/inbox?since=N, and SSE GET /v1/nudge (Last-Event-ID resume).
//
// This is the DI layer where core/msg and internal/wire legally meet
// (mirrors-not-imports, ADR-20): core sees only the msg.Transport interface;
// the wire envelope shapes live here. Its retry/reconnect schedule is the
// documented msg.Backoff (exponential base 1s ×2, cap 60s, ±20% jitter —
// DESIGN §13), consumed by the Syncer's Run loop between Nudge reconnects and
// failed ticks; the standalone poll fallback (60s ±20% jitter, floor 30s) is
// msg.PollFallbackInterval.
type msgTransport struct {
	client *http.Client
	base   string // https://host:port
	devID  string // optional X-Dev-ID (dev-auth seam); enrolled certs carry identity otherwise

	mu          sync.Mutex
	lastEventID string // SSE resume cursor, kept across Nudge reconnects
}

// newMsgTransport builds the spine transport over an already-configured HTTP
// client (use agentClient for the pinned/enrolled or dev transports).
func newMsgTransport(client *http.Client, base, devID string) *msgTransport {
	return &msgTransport{client: client, base: strings.TrimRight(base, "/"), devID: devID}
}

// Push delivers the outbox flush as ONE coalesced Transport call per tick
// (VAL-QUEUE-005); underneath it issues one POST /v1/outbox per envelope (the
// route accepts a single Envelope). It stops at the first failure and returns
// the acks collected so far — those records are delivered; the rest stay
// queued for the next tick (at-least-once; the server dedupes on client_uuid,
// RES-11c).
func (t *msgTransport) Push(ctx context.Context, batch []msg.Message) ([]msg.Ack, error) {
	var acks []msg.Ack
	for i := range batch {
		seq, err := t.pushOne(ctx, batch[i])
		if err != nil {
			return acks, err
		}
		acks = append(acks, msg.Ack{ThreadID: batch[i].ThreadID, ClientUUID: batch[i].ClientUUID, Seq: seq})
	}
	return acks, nil
}

func (t *msgTransport) pushOne(ctx context.Context, m msg.Message) (int64, error) {
	// msg.Message marshals byte-identically to wire.Message (the T2 parity
	// golden), so it rides Envelope.Body directly.
	payload, err := json.Marshal(m)
	if err != nil {
		return 0, fmt.Errorf("msg transport: marshal message: %w", err)
	}
	env := wire.Envelope{
		SchemaVersion: "1",
		Kind:          m.Kind,
		ID:            m.ClientUUID, // the idempotency/dedupe key
		SentAt:        m.At,         // advisory; server time is authoritative
		Body:          payload,
	}
	body, err := json.Marshal(env)
	if err != nil {
		return 0, fmt.Errorf("msg transport: marshal envelope: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.base+"/v1/outbox", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	t.setIdentity(req)
	res, err := t.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return 0, fmt.Errorf("msg transport: outbox returned %s: %s", res.Status, strings.TrimSpace(string(b)))
	}
	var ack wire.OutboxResponse
	if err := json.NewDecoder(res.Body).Decode(&ack); err != nil {
		return 0, fmt.Errorf("msg transport: decode outbox ack: %w", err)
	}
	return ack.Seq, nil
}

// Pull fetches GET /v1/inbox?since=N — the authoritative pull path. A
// 304/no-change response returns (nil, since, nil): zero messages re-fetched
// (VAL-QUEUE-005).
func (t *msgTransport) Pull(ctx context.Context, since int64) ([]msg.Message, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/v1/inbox?since=%d", t.base, since), nil)
	if err != nil {
		return nil, 0, err
	}
	t.setIdentity(req)
	res, err := t.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotModified {
		return nil, since, nil
	}
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return nil, 0, fmt.Errorf("msg transport: inbox returned %s: %s", res.Status, strings.TrimSpace(string(b)))
	}
	// Decode straight into msg.Message — the wire.Message JSON is
	// field-identical (parity golden), so no per-field conversion layer.
	var page struct {
		Messages []msg.Message `json:"messages"`
		Next     int64         `json:"next"`
	}
	if err := json.NewDecoder(res.Body).Decode(&page); err != nil {
		return nil, 0, fmt.Errorf("msg transport: decode inbox: %w", err)
	}
	return page.Messages, page.Next, nil
}

// Nudge subscribes SSE GET /v1/nudge and calls sink.OnInbox for every "inbox"
// event, blocking until the stream drops or ctx is cancelled (VAL-QUEUE-007).
// Last-Event-ID is tracked across reconnects so a resubscribe replays only
// missed events; the caller (Syncer.Run) spaces reconnects on the Backoff
// schedule. A 503 poll_fallback (soft cap) surfaces as an error — the poll
// fallback loop keeps delivery alive; the pull path is authoritative, so no
// event is ever lost (RES-16).
func (t *msgTransport) Nudge(ctx context.Context, lastEventID string, sink msg.NudgeSink) error {
	t.mu.Lock()
	if t.lastEventID == "" && lastEventID != "" {
		t.lastEventID = lastEventID
	}
	resume := t.lastEventID
	t.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.base+"/v1/nudge", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	if resume != "" {
		req.Header.Set("Last-Event-ID", resume)
	}
	t.setIdentity(req)

	// The stream must outlive the client's per-request Timeout (which caps the
	// WHOLE response, body included) — clone the client with the same pinned
	// transport and no timeout; lifetime is governed by ctx.
	stream := *t.client
	stream.Timeout = 0
	res, err := stream.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return fmt.Errorf("msg transport: nudge returned %s: %s", res.Status, strings.TrimSpace(string(b)))
	}

	// SSE frame parse (the wire.SSEFrame.Encode shape): id/event/data lines,
	// blank line dispatches, ":"-prefixed comment lines are keep-alives.
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	var event, id string
	var data []string
	dispatch := func() {
		if id != "" {
			t.mu.Lock()
			t.lastEventID = id
			t.mu.Unlock()
		}
		if event == wire.EventInbox {
			var hint wire.InboxEvent
			_ = json.Unmarshal([]byte(strings.Join(data, "\n")), &hint)
			sink.OnInbox(hint.Since)
		}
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
		return ctx.Err()
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("msg transport: nudge stream: %w", err)
	}
	return nil // clean server-side close (drain); caller resubscribes
}

// setIdentity applies the dev-auth header seam when configured; enrolled
// transports carry identity in the client certificate instead (SEAM-AUTH).
func (t *msgTransport) setIdentity(req *http.Request) {
	if t.devID != "" {
		req.Header.Set("X-Dev-ID", t.devID)
	}
}

// Purge is the spine implementation of msg.PurgeSignaler (CHAT-015/016): it
// signals server-side erasure for the scope by riding the agent-plane consent
// revoke (POST /v1/consent action=revoke), which runs the server's two-phase
// purge and returns the purge proof. FirePurgeIntent fires this through the
// RAW transport (never the consent gate), so a scope whose consent was revoked
// while offline is still erased server-side on the next reconnect. A non-200
// leaves the durable intent in place to retry — the intent is never dropped.
func (t *msgTransport) Purge(ctx context.Context, scope msg.PurgeScope) error {
	// The messaging purge domain maps onto the "chat" consent scope; PurgeAll
	// (offboarding) still erases the chat plane here — the wider offboard runs
	// through /v1/devs/{id}/revoke, not this sync signal.
	consentScope := string(scope)
	if scope == msg.PurgeAll {
		consentScope = string(msg.PurgeChat)
	}
	body, err := json.Marshal(map[string]string{"scope": consentScope, "action": "revoke"})
	if err != nil {
		return fmt.Errorf("msg transport: marshal purge: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.base+"/v1/consent", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	t.setIdentity(req)
	res, err := t.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return fmt.Errorf("msg transport: consent purge returned %s: %s", res.Status, strings.TrimSpace(string(b)))
	}
	return nil
}

// buildSyncInbox constructs the shipped message-sync closure (VAL-MSG-WIRE-001,
// SEAL-MSG). It is the ONE production DI path for message sync, called from
// cmd/tokenomics/main.go's msgServer!="" branch. It wraps the spine transport
// in the chat-consent gate BEFORE constructing the Syncer — so every message
// the Syncer transports is consent-gated (the consent-bypass fix) — and fires
// the durable purge intent on every tick through the RAW transport tr, which
// bypasses the gate (the purge is the one send a revoke never blocks, so a
// pending server-purge intent is flushed on each sync — the message-loss fix).
// The 30s per-tick timeout and error propagation are preserved; a purge-signal
// error is joined with the tick error so neither is swallowed.
func buildSyncInbox(store *msg.Store, tr *msgTransport) func() error {
	syncer := msg.NewSyncer(store, msg.GateTransport(store, tr))
	return func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, purgeErr := msg.FirePurgeIntent(ctx, store, tr)
		tickErr := syncer.Tick(ctx)
		return errors.Join(purgeErr, tickErr)
	}
}
