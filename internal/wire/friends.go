package wire

import "time"

// FriendEdge is one row of the authoritative friend-relation read served by
// GET /v1/friends (RES-FRIEND item 4, VAL-FRIEND-014): the server-applied
// relation between the calling dev and PeerID, reflecting exactly the
// Transition results spine applied — a client-asserted or stale value never
// appears here. State is "pending" | "accepted" | "blocked" (the caller's OWN
// outgoing block); RequestedBy lets the client derive pending_out vs
// pending_in. A block AGAINST the caller is never carried in any response
// (no blocked_in — ADR-T5-4, VAL-FRIEND-010).
type FriendEdge struct {
	PeerID      string    `json:"peer_id"`
	State       string    `json:"state"`
	RequestedBy string    `json:"requested_by,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// FriendsResponse is the GET /v1/friends body: the caller's complete
// authoritative edge set (a concrete array, never null). It backs
// Substrate.Friends(ctx)->[]Edge and friends-only presence (RES-15).
type FriendsResponse struct {
	Edges []FriendEdge `json:"edges"`
}
