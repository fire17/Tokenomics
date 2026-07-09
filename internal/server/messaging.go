package server

import (
	"io"
	"net/http"
	"strconv"

	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// handleInbox serves GET /v1/inbox?since=N (mTLS): the authoritative pull path.
// It returns the caller's messages with seq > N ordered by ascending per-thread
// seq, plus a Next cursor for the following page. Because the pull is
// authoritative, a missed SSE nudge loses no state (RES-16, VAL-PROTO-001).
func (s *Server) handleInbox(w http.ResponseWriter, r *http.Request) {
	devID, ok := s.requireAgent(w, r)
	if !ok {
		return
	}
	if s.messages == nil {
		writeError(w, r, http.StatusServiceUnavailable, "message transport not configured")
		return
	}

	var since int64
	if q := r.URL.Query().Get("since"); q != "" {
		v, err := strconv.ParseInt(q, 10, 64)
		if err != nil || v < 0 {
			writeError(w, r, http.StatusBadRequest, "since must be a non-negative integer cursor")
			return
		}
		since = v
	}

	page, next, err := s.messages.Since(r.Context(), devID, since, 0)
	if err != nil {
		s.log.Error("inbox pull", "dev", devID, "err", err)
		writeError(w, r, http.StatusInternalServerError, "inbox read failed")
		return
	}
	// Always emit a concrete (never null) messages array for a stable wire shape.
	if page == nil {
		page = []wire.Message{}
	}
	writeJSON(w, r, http.StatusOK, wire.InboxResponse{Messages: page, Next: next})
}

// handleOutbox serves POST /v1/outbox (mTLS): it accepts an Envelope of an
// accepted kind (chat|feedback|suggestion|share), assigns a server-authoritative
// per-thread seq and At, dedupes on the client UUID (Envelope.ID), and returns
// {seq}. A re-POST of an identical envelope yields the SAME seq and creates no
// duplicate row (RES-11c, at-least-once + dedupe, VAL-PROTO-002). On accept it
// nudges each thread participant's /v1/nudge stream with an inbox event.
func (s *Server) handleOutbox(w http.ResponseWriter, r *http.Request) {
	devID, ok := s.requireAgent(w, r)
	if !ok {
		return
	}

	// The middleware already wraps r.Body in a MaxBytesReader (256KB cap); a body
	// over the cap surfaces as a MaxBytesError here → 413.
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if isMaxBytesError(err) {
			writeError(w, r, http.StatusRequestEntityTooLarge, "envelope exceeds size cap")
			return
		}
		writeError(w, r, http.StatusBadRequest, "unreadable body")
		return
	}
	env, err := wire.DecodeEnvelope(body)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "malformed envelope")
		return
	}
	// friend-msg is a CONTROL frame, not chat (RES-FRIEND, VAL-FRIEND-001): it is
	// dispatched to the friend-control interpreter — which mutates the friends
	// edge server-side and stores no inbox row — before any message-transport
	// requirement (no MessageStore, no dedupe id) applies.
	if env.Kind == wire.KindFriendMsg {
		s.handleFriendControl(w, r, devID, env)
		return
	}
	if s.messages == nil {
		writeError(w, r, http.StatusServiceUnavailable, "message transport not configured")
		return
	}
	if env.ID == "" {
		writeError(w, r, http.StatusBadRequest, "envelope id required (dedupe key)")
		return
	}
	// The accepted kind set is chat|feedback|suggestion|share (VAL-PROTO-002).
	// friend-msg is interpreted above; rec-share rides via the social track's
	// registration.
	if !wire.OutboxKind(env.Kind) {
		writeError(w, r, http.StatusBadRequest, "unaccepted envelope kind")
		return
	}

	// The envelope Body carries a marshalled Message (thread/body/rec/rating).
	msg, err := wire.DecodeMessage(env.Body)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "malformed message payload")
		return
	}
	if msg.ThreadID == "" {
		writeError(w, r, http.StatusBadRequest, "message thread_id required")
		return
	}

	// Block-drop-at-ingress (RES-FRIEND item 3, VAL-FRIEND-011/012): when every
	// recipient has blocked the sender, ACCEPT with the normal-path status and a
	// plausible {seq} — observably indistinguishable from a delivered send — but
	// create no messages row, deliver nothing to any inbox, and publish no
	// nudge/fleet event. Decided before any store mutation (VAL-FRIEND-013).
	if dropped, seq := s.blockDropAtIngress(r.Context(), devID, msg.ThreadID, env.ID); dropped {
		writeJSON(w, r, http.StatusOK, wire.OutboxResponse{Seq: seq})
		return
	}

	// Server-authoritative fields: identity from the verified mTLS peer, kind from
	// the envelope, dedupe key = Envelope.ID. Seq and At are assigned by the store.
	msg.From = devID
	msg.Kind = env.Kind
	msg.ClientUUID = env.ID
	msg.Seq = 0 // store assigns

	stored, err := s.messages.Append(r.Context(), msg)
	if err != nil {
		s.log.Error("outbox append", "dev", devID, "err", err)
		writeError(w, r, http.StatusInternalServerError, "outbox write failed")
		return
	}

	// One bus publish nudges each participant's agent stream AND the admin fleet
	// stream that a new message landed. The hint is authoritative-pull-friendly:
	// since = seq-1. The sender is excluded from the nudge set (it already knows).
	hint := wire.InboxEvent{Since: stored.Seq - 1}
	recipients := make([]string, 0)
	for _, p := range store.ThreadParticipants(stored.ThreadID) {
		if p == devID {
			continue
		}
		recipients = append(recipients, p)
	}
	s.bus.publish(r.Context(), Event{Kind: EventInbox, Fleet: true, FleetName: EventInbox, Payload: hint, NudgeDevs: recipients, NudgeName: wire.EventInbox})

	writeJSON(w, r, http.StatusOK, wire.OutboxResponse{Seq: stored.Seq})
}
