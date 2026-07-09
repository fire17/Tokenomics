package server

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"tokenomics/internal/wire"
)

// MaxNudgeStreams is the v1 single-process soft cap on concurrent /v1/nudge SSE
// streams (VAL-PROTO-003). Beyond it the agent is told to fall back to a ~15m
// jittered poll of GET /v1/inbox — the pull path is authoritative, so polling
// loses no state. The >5k-device backplane that raises this is SEAM-SVC.
const MaxNudgeStreams = 2000

// pollFallbackBase is the base poll interval an over-cap agent is told to use; a
// per-response jitter (±25%) spreads reconnects so the herd does not resynchronize.
const pollFallbackBase = 15 * time.Minute

// nudgeStream is one dev's private event stream: a monotonic id source, a
// bounded replay buffer for Last-Event-ID resume, and its live subscribers. It
// mirrors the admin eventHub but is keyed per dev so an agent only sees events
// for its own threads/config (plus fleet-wide freeze).
type nudgeStream struct {
	mu     sync.Mutex
	nextID int64
	buf    []sseEvent // most-recent last, len ≤ sseBufferSize
	subs   map[int]chan sseEvent
	subSeq int
}

func newNudgeStream() *nudgeStream {
	return &nudgeStream{subs: map[int]chan sseEvent{}}
}

func (n *nudgeStream) publish(name string, data []byte) int64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.nextID++
	ev := sseEvent{id: n.nextID, name: name, data: data}
	n.buf = append(n.buf, ev)
	if len(n.buf) > sseBufferSize {
		n.buf = n.buf[len(n.buf)-sseBufferSize:]
	}
	for _, ch := range n.subs {
		select {
		case ch <- ev:
		default: // slow consumer catches up via Last-Event-ID replay on reconnect
		}
	}
	return n.nextID
}

func (n *nudgeStream) subscribe(lastID int64) (<-chan sseEvent, func(), []sseEvent) {
	n.mu.Lock()
	defer n.mu.Unlock()
	var replay []sseEvent
	for _, ev := range n.buf {
		if ev.id > lastID {
			replay = append(replay, ev)
		}
	}
	ch := make(chan sseEvent, 64)
	id := n.subSeq
	n.subSeq++
	n.subs[id] = ch
	unsub := func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		if c, ok := n.subs[id]; ok {
			delete(n.subs, id)
			close(c)
		}
	}
	return ch, unsub, replay
}

// nudgeHub owns every dev's nudgeStream and the global live-stream counter that
// enforces the soft cap. Streams are created lazily and kept (a dev reconnecting
// resumes its replay buffer); the map is small relative to the fleet.
type nudgeHub struct {
	mu      sync.Mutex
	streams map[string]*nudgeStream
	live    atomic.Int64 // concurrent open SSE connections (soft-cap gate)
}

func newNudgeHub() *nudgeHub {
	return &nudgeHub{streams: map[string]*nudgeStream{}}
}

func (h *nudgeHub) stream(devID string) *nudgeStream {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.streams[devID]
	if !ok {
		s = newNudgeStream()
		h.streams[devID] = s
	}
	return s
}

// publish emits an event to one dev's stream (creating it if absent).
func (h *nudgeHub) publish(devID, name string, data []byte) int64 {
	return h.stream(devID).publish(name, data)
}

// broadcast emits an event to every known dev stream (fleet-wide freeze).
func (h *nudgeHub) broadcast(name string, data []byte) {
	h.mu.Lock()
	streams := make([]*nudgeStream, 0, len(h.streams))
	for _, s := range h.streams {
		streams = append(streams, s)
	}
	h.mu.Unlock()
	for _, s := range streams {
		s.publish(name, data)
	}
}

// PublishNudge emits an agent nudge event (desired-changed | inbox | freeze) to
// one dev's /v1/nudge stream via the unified bus. It returns the assigned
// monotonic event id.
func (s *Server) PublishNudge(devID, name string, payload any) int64 {
	return s.bus.publish(context.Background(), Event{Kind: name, NudgeDevs: []string{devID}, NudgeName: name, NudgePayload: payload}).nudgeID
}

// BroadcastNudge emits a fleet-wide nudge (freeze) to every open agent stream via
// the unified bus.
func (s *Server) BroadcastNudge(name string, payload any) {
	s.bus.publish(context.Background(), Event{Kind: name, NudgeBroadcast: true, NudgeName: name, NudgePayload: payload})
}

// notifyDesiredChangedFleet is the production emitter of wire.EventDesiredChanged
// (RES-16): whenever a config mutation changes the RESOLVED desired state of the
// whole fleet it nudges each affected agent to re-pull GET /v1/desired. The org
// default is the single fleet-wide resolution input (there is no per-dev override
// in v1), so an org-default change affects EVERY enrolled device — the affected
// set is the full store device list, computed here from s.store.Devs.
//
// It emits per-dev via PublishNudge (not BroadcastNudge) for two reasons: the
// affected set is derived from the authoritative device list rather than from
// whichever streams happen to be open, and PublishNudge buffers the event on each
// dev's stream so an agent that subscribes a beat later still replays it on
// connect. A disconnected agent re-pulls /v1/desired on reconnect regardless (the
// pull path is authoritative), so a missed nudge loses no state. This is the
// client-reachable emitter re-proven by V-SRV-PROTO-*-B; before it, the event had
// no production caller (an agent never learned of desired-state changes over SSE).
func (s *Server) notifyDesiredChangedFleet(ctx context.Context, hint any) {
	if s.store == nil {
		return
	}
	devs, err := s.store.Devs(ctx)
	if err != nil {
		s.log.Error("desired-changed nudge: device list", "err", err)
		return
	}
	devIDs := make([]string, 0, len(devs))
	for _, d := range devs {
		devIDs = append(devIDs, d.DevID)
	}
	s.bus.publish(ctx, Event{Kind: wire.EventDesiredChanged, NudgeDevs: devIDs, NudgeName: wire.EventDesiredChanged, NudgePayload: hint})
}

func marshalEvent(payload any) []byte {
	switch v := payload.(type) {
	case nil:
		return []byte("{}")
	case []byte:
		return v
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return []byte("{}")
		}
		return b
	}
}

// handleNudge streams the agent nudge events over SSE (HTTP/2). It requires a
// verified mTLS agent identity, honors Last-Event-ID for gapless resume, and
// enforces the MaxNudgeStreams soft cap: an over-cap client gets a 503 with a
// Retry-After telling it to fall back to a ~15m jittered inbox poll (RES-16 — the
// pull path is authoritative, so no event is lost). The stream holds open until
// the client disconnects or the server drains.
func (s *Server) handleNudge(w http.ResponseWriter, r *http.Request) {
	devID, ok := s.requireAgent(w, r)
	if !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, r, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	// ---- Soft-cap admission (VAL-PROTO-003) --------------------------------
	if n := s.nudge.live.Add(1); n > MaxNudgeStreams {
		s.nudge.live.Add(-1)
		secs := pollFallbackSeconds()
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		writeJSON(w, r, http.StatusServiceUnavailable, map[string]any{
			"error":              "poll_fallback",
			"message":            "nudge stream soft cap reached; poll GET /v1/inbox",
			"poll_after_seconds": secs,
		})
		return
	}
	defer s.nudge.live.Add(-1)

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

	ch, unsub, replay := s.nudge.stream(devID).subscribe(lastID)
	defer unsub()

	// An initial SSE comment flushes headers+first bytes so the client observes an
	// open stream immediately (before the first real event).
	_, _ = w.Write([]byte(": connected\n\n"))
	flusher.Flush()

	writeFrame := func(ev sseEvent) bool {
		frame := wire.SSEFrame{ID: wire.EventID(ev.id), Event: ev.name, Data: ev.data}
		if _, err := w.Write(frame.Encode()); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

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

// pollFallbackSeconds is the ~15m poll interval with ±25% jitter so over-cap
// agents do not reconnect in a synchronized herd.
func pollFallbackSeconds() int {
	base := pollFallbackBase.Seconds()
	jitter := base * 0.25 * (rand.Float64()*2 - 1) // ±25%
	return int(base + jitter)
}
