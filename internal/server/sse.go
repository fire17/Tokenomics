package server

import (
	"context"
	"net/http"
	"sync"

	"tokenomics/internal/wire"
)

// Admin SSE event names (VAL-SRV-003 / RES-16). The admin audience uses the same
// `inbox` event name as the agent nudge stream — one event name, two audiences.
const (
	EventFleetTile         = "fleet-tile"
	EventDevRevoked        = "dev-revoked"
	EventRollout           = "rollout"
	EventFreeze            = wire.EventFreeze // "freeze" — shared with the agent stream
	EventAssignmentChanged = "assignment-changed"
	EventInbox             = wire.EventInbox // "inbox" — shared name, admin+agent (RES-16)
	EventRelease           = "release"       // a ROOT-signed release pointer was published to desired state
)

// sseBufferSize bounds the replay ring buffer: reconnects within this many recent
// events resume gaplessly; older gaps fall back to a full reload (P10 bounded).
const sseBufferSize = 1024

// sseEvent is one buffered/broadcast event with its monotonic stream id.
type sseEvent struct {
	id   int64
	name string
	data []byte
}

// eventHub is the ONE SSE fan-out hub type (VAL-EVENTBUS-001): a monotonic id
// source, a bounded replay buffer, and a set of live subscribers. The admin
// fleet-events stream is one instance; each dev's /v1/nudge stream is another
// (keyed by nudgeHub). Publish assigns the next id, buffers the event, and
// non-blockingly fans it out. Subscribe atomically snapshots the buffer (for
// Last-Event-ID replay) and registers a live channel so no event is dropped or
// duplicated across the handoff.
type eventHub struct {
	mu     sync.Mutex
	nextID int64
	buf    []sseEvent // ring, most-recent last, len ≤ sseBufferSize
	subs   map[int]chan sseEvent
	subSeq int
}

func newEventHub() *eventHub {
	return &eventHub{subs: map[int]chan sseEvent{}}
}

// Publish assigns the next monotonic id, appends to the replay buffer, and fans
// the event out to live subscribers without blocking on a slow client (a slow
// client recovers via Last-Event-ID replay).
func (h *eventHub) Publish(name string, data []byte) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextID++
	ev := sseEvent{id: h.nextID, name: name, data: data}
	h.buf = append(h.buf, ev)
	if len(h.buf) > sseBufferSize {
		h.buf = h.buf[len(h.buf)-sseBufferSize:]
	}
	for _, ch := range h.subs {
		select {
		case ch <- ev:
		default: // slow consumer — it will catch up via replay on reconnect
		}
	}
	return h.nextID
}

// subscribe registers a live subscriber and returns its channel, an unsubscribe
// func, and the set of buffered events with id > lastID (the gapless replay). The
// buffer snapshot and channel registration happen under one lock, so the replay
// covers (lastID, maxBuffered] and the channel covers everything strictly after
// — no gap, no duplicate.
func (h *eventHub) subscribe(lastID int64) (<-chan sseEvent, func(), []sseEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var replay []sseEvent
	for _, ev := range h.buf {
		if ev.id > lastID {
			replay = append(replay, ev)
		}
	}
	ch := make(chan sseEvent, 64)
	id := h.subSeq
	h.subSeq++
	h.subs[id] = ch
	unsub := func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if c, ok := h.subs[id]; ok {
			delete(h.subs, id)
			close(c)
		}
	}
	return ch, unsub, replay
}

// dropAll force-closes every live subscriber (a server-side connection reset,
// e.g. an LB restart). Buffered events and ids survive, so a reconnecting
// client resumes via Last-Event-ID. Channels are removed from the map before
// closing, so a racing Publish or the handler's deferred unsubscribe no-op.
func (h *eventHub) dropAll() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := len(h.subs)
	for id, ch := range h.subs {
		delete(h.subs, id)
		close(ch)
	}
	return n
}

// DropFleetStreams force-closes all live fleet-events SSE subscribers,
// simulating a mid-stream connection reset while the server (and its replay
// buffer) stay up. Used by the dev test seam to drive client reconnect/resume
// behavior (VAL-SPA-023/024/025) against the real stream.
func (s *Server) DropFleetStreams() int { return s.hub.dropAll() }

// PublishFleetEvent publishes an admin-only fleet event with a JSON payload. It is
// the entry point adjacent slices use to emit fleet-tile / dev-revoked /
// assignment-changed events. It routes through the unified event bus (SSE-only
// Event), so every fleet emission shares the one publish path; the returned SSE id
// feeds the dev-events relay + tests. ctx is threaded to the bus for cancellation/
// trace propagation (the SSE sink itself is non-blocking).
func (s *Server) PublishFleetEvent(ctx context.Context, name string, payload any) int64 {
	return s.bus.publish(ctx, Event{Kind: name, Fleet: true, FleetName: name, Payload: payload}).fleetID
}

// handleFleetEvents streams the admin fleet events over SSE (HTTP/2). It requires
// an authenticated admin session with CapReadFleet, honors Last-Event-ID for
// gapless resume, and holds the connection open until the client disconnects
// (request context cancellation) — draining cleanly with no goroutine leak.
func (s *Server) handleFleetEvents(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, r, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	// Resume point: the Last-Event-ID header (browser EventSource) or an explicit
	// query override (curl/tests).
	lastRaw := r.Header.Get("Last-Event-ID")
	if q := r.URL.Query().Get("last_event_id"); q != "" {
		lastRaw = q
	}
	lastID, _ := wire.ParseEventID(lastRaw)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	ch, unsub, replay := s.hub.subscribe(lastID)
	defer unsub()

	writeFrame := func(ev sseEvent) bool {
		frame := wire.SSEFrame{ID: wire.EventID(ev.id), Event: ev.name, Data: ev.data}
		if _, err := w.Write(frame.Encode()); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	// Gapless replay of everything missed since Last-Event-ID.
	for _, ev := range replay {
		if !writeFrame(ev) {
			return
		}
	}
	flusher.Flush()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.stopSSE:
			// Graceful drain: close the stream so shutdown completes promptly.
			return
		case ev, open := <-ch:
			if !open {
				return
			}
			if !writeFrame(ev) {
				return
			}
		}
	}
}
