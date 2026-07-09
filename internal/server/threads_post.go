package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// threadPostRequest is the admin→dev send body: a plaintext chat message. kind
// defaults to "chat" — the only kind an admin originates today.
type threadPostRequest struct {
	Body string `json:"body"`
	Kind string `json:"kind,omitempty"`
}

// handleThreadPost serves POST /v1/threads/{id} (admin OIDC session, CSRF +
// Idempotency-wrapped): the admin→dev SEND that completes §D "bi-directional
// secured chat". The dev→admin direction already exists (agent mTLS POST
// /v1/outbox); this is its mirror on the admin plane.
//
// It requires CapMessageDev (Owner/Admin/TeamAdmin — NEVER a read-only Auditor or
// Viewer), accepts a plaintext body into an "admin:<dev>" thread ONLY (an admin
// does not originate into peer dev threads), and enqueues it From="admin" with a
// server-assigned seq via the SAME store.MessageStore.Append the outbox uses — so
// at-rest AES-GCM encryption and the authoritative pull_seq cursor apply
// identically. It then nudges the dev participant's stream so `agent sync` / the
// TUI thread view surfaces the message without polling. The Idempotency-Key
// header doubles as the store dedupe id: a re-send returns the same seq and never
// appends a duplicate row (RES-11a/c).
func (s *Server) handleThreadPost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapMessageDev)
	if !ok {
		return
	}
	if s.messages == nil {
		writeError(w, r, http.StatusServiceUnavailable, "message store not configured")
		return
	}

	threadID := r.PathValue("id")
	participants := store.ThreadParticipants(threadID)
	if len(participants) == 0 {
		writeError(w, r, http.StatusNotFound, "unknown thread")
		return
	}
	// Admin messaging is scoped to the admin↔dev channel: originate ONLY into an
	// "admin:<dev>" thread, never a peer:<a>+<b> dev-to-dev thread.
	if !strings.HasPrefix(threadID, "admin:") {
		writeError(w, r, http.StatusForbidden, "admin may only message an admin:<dev> thread")
		return
	}
	// Team-scoping (GAP-005, closes the bimodal Can/CanTarget leak): a delegated
	// TeamAdmin holds CapMessageDev but may message ONLY devs within a team it
	// administers. Owner/Admin (fleet scope) pass through. The target dev's team is
	// resolved from its inventory row; an unknown dev or a dev with no team fails
	// closed for a team-scoped principal.
	devID := strings.TrimPrefix(threadID, "admin:")
	// The dev row may not exist yet (an admin can message a thread for a device
	// that has not enrolled). A missing row means "no team" → a fleet principal
	// (Owner/Admin) still passes, a team-scoped one fails closed. Only a real
	// lookup fault is a 500.
	dev, err := s.store.Dev(r.Context(), devID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusInternalServerError, "dev lookup failed")
		return
	}
	if !p.CanTarget(CapMessageDev, devTeamTarget(dev)) {
		writeError(w, r, http.StatusForbidden, "dev outside your team scope")
		return
	}

	// The Idempotency-Key doubles as the store-level dedupe id. Required here (unlike
	// the pass-through withIdempotency default) so an admin re-send is always safe.
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		writeError(w, r, http.StatusBadRequest, "Idempotency-Key header required")
		return
	}

	body, err := io.ReadAll(r.Body) // the middleware caps r.Body at 256KB → MaxBytesError
	if err != nil {
		if isMaxBytesError(err) {
			writeError(w, r, http.StatusRequestEntityTooLarge, "message exceeds size cap")
			return
		}
		writeError(w, r, http.StatusBadRequest, "unreadable body")
		return
	}
	var req threadPostRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "malformed request")
		return
	}
	if strings.TrimSpace(req.Body) == "" {
		writeError(w, r, http.StatusBadRequest, "message body required")
		return
	}
	kind := req.Kind
	if kind == "" {
		kind = wire.KindChat
	}
	if kind != wire.KindChat {
		writeError(w, r, http.StatusBadRequest, "admin may only originate a chat message")
		return
	}

	// Server-authoritative fields: From is the generic "admin" label the wire
	// contract defines (the acting principal is on the audit trail); seq + At are
	// assigned by the store. EnvelopeV "1" = plaintext-in-TLS (store encrypts at rest).
	msg := wire.Message{
		ThreadID:   threadID,
		From:       "admin",
		Kind:       kind,
		EnvelopeV:  "1",
		Body:       []byte(req.Body),
		ClientUUID: key,
	}
	stored, err := s.messages.Append(r.Context(), msg)
	if err != nil {
		s.log.Error("thread post append", "thread", threadID, "err", err)
		writeError(w, r, http.StatusInternalServerError, "message write failed")
		return
	}

	// One bus publish nudges the dev participants' agent streams + the admin fleet
	// stream — the authoritative-pull hint (since = seq-1), mirroring outbox.
	hint := wire.InboxEvent{Since: stored.Seq - 1}
	s.bus.publish(r.Context(), Event{Kind: EventInbox, Fleet: true, FleetName: EventInbox, Payload: hint, NudgeDevs: participants, NudgeName: wire.EventInbox})

	writeJSON(w, r, http.StatusCreated, map[string]any{"seq": stored.Seq, "thread_id": threadID})
}
