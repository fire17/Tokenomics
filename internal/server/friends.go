package server

// Friend-control ingress (RES-FRIEND, docs/design/RECONCILIATION.md §3):
// a Message{Kind:"friend-msg"} POSTed to /v1/outbox carries the social-owned
// FriendControl{schema_version,action,peer} frame OPAQUELY. Spine decodes it
// authoritatively with the local mirror struct below — it never imports
// internal/core/social (mirrors-not-imports, VAL-FRIEND-002; the parity golden
// testdata/friend_control_parity.golden pins the frame so the marshaller and
// this interpreter cannot drift, VAL-FRIEND-003) — and applies social's pure
// Transition table server-side via store.ApplyFriendAction (VAL-FRIEND-005).
// A friend-msg is a control frame, not chat: it never creates an inbox row.

import (
	"encoding/json"
	"errors"
	"net/http"

	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// friendControlSchemaVersion is the FriendControl frame version this build
// understands. Anything else is log+ack'd with no mutation (P20, VAL-FRIEND-004).
const friendControlSchemaVersion = "1"

// friendControl is the spine-local MIRROR of social.FriendControl
// (social/INTERFACES.md §6). Field set and JSON keys are pinned by the parity
// golden; never import the social package here.
type friendControl struct {
	SchemaVersion string `json:"schema_version"` // "1"; readers tolerant (P20)
	Action        string `json:"action"`         // one of the 7 FriendAction verbs
	Peer          string `json:"peer"`           // target dev_id — target-only, never an identity claim
}

// friendAck is the uniform 202 body for an accepted friend-control frame. An
// applied action, a silently-dropped one (block privacy, 202-never-resolve),
// and an unknown-schema log+ack all return exactly this — deliberately
// indistinguishable to the sender.
type friendAck struct {
	Status string `json:"status"`
}

// handleFriendsRead serves GET /v1/friends (mTLS): the AUTHORITATIVE edge read
// backing Substrate.Friends(ctx)->[]Edge and friends-only presence (RES-FRIEND
// item 4, VAL-FRIEND-014). It projects exactly the server-applied Transition
// results for the authenticated dev — friends edges plus the dev's own
// outgoing blocks — and never a block against the dev: no blocked_in field or
// state exists anywhere in the response, so a blocked caller reads a plain
// stranger relationship (ADR-T5-4, VAL-FRIEND-010). The route takes no
// client-asserted state at all; nothing a client sends can override the
// returned set.
func (s *Server) handleFriendsRead(w http.ResponseWriter, r *http.Request) {
	devID, ok := s.requireAgent(w, r)
	if !ok {
		return
	}
	rows, err := s.store.FriendEdgesFor(r.Context(), devID)
	if err != nil {
		s.log.Error("friends read", "dev", devID, "err", err)
		writeError(w, r, http.StatusInternalServerError, "friends read failed")
		return
	}
	edges := make([]wire.FriendEdge, 0, len(rows))
	for _, e := range rows {
		edges = append(edges, wire.FriendEdge{
			PeerID: e.PeerID, State: e.State, RequestedBy: e.RequestedBy, UpdatedAt: e.UpdatedAt,
		})
	}
	writeJSON(w, r, http.StatusOK, wire.FriendsResponse{Edges: edges})
}

// handleFriendControl interprets one friend-msg envelope for the
// mTLS-authenticated devID. The actor is ALWAYS the server-stamped identity —
// any dev_id/from claim in the envelope or nested message is ignored, and
// FriendControl.Peer is read only as the action's target (VAL-FRIEND-007).
func (s *Server) handleFriendControl(w http.ResponseWriter, r *http.Request, devID string, env wire.Envelope) {
	var fc friendControl
	if err := json.Unmarshal(env.Body, &fc); err != nil {
		writeError(w, r, http.StatusBadRequest, "malformed friend-control frame")
		return
	}
	if fc.Action == "" && fc.Peer == "" {
		// The frame may ride nested in Message.Body (the chat-shaped path). A
		// marshalled Message has no action/peer keys, so an empty action+peer
		// after the direct decode is an exact discriminator.
		if m, err := wire.DecodeMessage(env.Body); err == nil && len(m.Body) > 0 {
			if err := json.Unmarshal(m.Body, &fc); err != nil {
				writeError(w, r, http.StatusBadRequest, "malformed friend-control frame")
				return
			}
		}
	}

	if fc.SchemaVersion != friendControlSchemaVersion {
		// Forward-compat (VAL-FRIEND-004): a frame from a newer social schema is
		// acknowledged, logged, and applied NOWHERE — never rejected.
		s.log.Info("friend-msg: unknown FriendControl schema_version log+ack",
			"dev", devID, "schema_version", fc.SchemaVersion)
		writeJSON(w, r, http.StatusAccepted, friendAck{Status: "accepted"})
		return
	}
	// The peer is validated for SHAPE only (non-empty, not self), never for
	// EXISTENCE: rejecting an unknown dev_id would turn this route into a
	// dev-enumeration oracle. A request to an unknown/unenrolled peer instead
	// creates a normal pending_out edge that simply never resolves, and a
	// request to a peer that has blocked the actor is silently dropped inside
	// ApplyFriendAction (block privacy). (Resolves W-FRIEND-SURFACE finding #4.)
	if fc.Peer == "" || fc.Peer == devID {
		writeError(w, r, http.StatusBadRequest, "friend-control peer must be another dev_id")
		return
	}

	_, err := s.store.ApplyFriendAction(r.Context(), devID, fc.Peer, store.FriendAction(fc.Action))
	switch {
	case errors.Is(err, store.ErrFriendUnknownAction), errors.Is(err, store.ErrFriendBadPeer):
		writeError(w, r, http.StatusBadRequest, "unknown friend action")
	case errors.Is(err, store.ErrFriendIllegal):
		// The pure Transition table refused the action from the current state;
		// nothing was written (VAL-FRIEND-006).
		writeError(w, r, http.StatusConflict, "friend action is not legal from the current relation state")
	case err != nil:
		s.log.Error("friend-msg: apply failed", "dev", devID, "err", err)
		writeError(w, r, http.StatusInternalServerError, "friend action failed")
	default:
		// Applied — or accepted-but-never-resolved (the target blocked the actor);
		// the two are deliberately identical on the wire.
		writeJSON(w, r, http.StatusAccepted, friendAck{Status: "accepted"})
	}
}
