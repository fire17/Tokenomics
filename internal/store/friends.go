package store

// RES-FRIEND (docs/design/RECONCILIATION.md §3): the friend substrate spine
// owns as the sole authoritative applier. The vocabulary below — the
// actor-relative FriendState, the 7 FriendAction verbs, and the pure
// FriendTransition table — is a spine-local MIRROR of the social-owned state
// machine (social/INTERFACES.md §6). Spine never imports internal/core/social
// (mirrors-not-imports, ADR-S16/ADR-20; VAL-FRIEND-002); the transition-table
// golden and the FriendControl parity golden pin the two sides so they cannot
// silently drift (VAL-FRIEND-003).
//
// Storage model: an undirected friends(a,b,state) edge whose state stays within
// {pending,accepted} — "blocked" is NEVER a friends state (ADR-T5-4,
// VAL-FRIEND-008) — plus a directed blocks(blocker,blocked) relation. block
// writes the directed row and drops any friend edge for the pair (so
// Transition(blocked, unblock)=stranger holds with no hidden memory; to the
// peer the drop is indistinguishable from an unnotified unfriend, preserving
// block privacy). decline/cancel/unfriend remove the edge.

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// FriendState is the ACTOR-RELATIVE relation state — the domain of the pure
// transition table. Mirror of social's FriendState (never imported).
type FriendState string

const (
	// FriendStranger is the null relation: no edge and no block between the pair.
	FriendStranger FriendState = "stranger"
	// FriendPendingOut means the actor sent a still-unanswered friend request.
	FriendPendingOut FriendState = "pending_out" // actor sent the request
	// FriendPendingIn means the peer sent a request the actor has not answered.
	FriendPendingIn FriendState = "pending_in" // peer sent the request
	// FriendAccepted means the pair are mutually friends.
	FriendAccepted FriendState = "accepted"
	// FriendBlocked means the actor has blocked the peer.
	FriendBlocked FriendState = "blocked" // actor has blocked the peer
)

// FriendAction is one of the 7 friend-control verbs. Mirror of social's
// FriendAction (never imported).
type FriendAction string

const (
	// FriendActRequest sends a friend request from the actor to the peer.
	FriendActRequest FriendAction = "request"
	// FriendActAccept accepts an incoming pending request.
	FriendActAccept FriendAction = "accept"
	// FriendActDecline declines an incoming pending request.
	FriendActDecline FriendAction = "decline"
	// FriendActCancel withdraws the actor's own outgoing request.
	FriendActCancel FriendAction = "cancel"
	// FriendActUnfriend removes an accepted friendship.
	FriendActUnfriend FriendAction = "unfriend"
	// FriendActBlock blocks the peer (legal from any non-blocked state).
	FriendActBlock FriendAction = "block"
	// FriendActUnblock removes the actor's block on the peer.
	FriendActUnblock FriendAction = "unblock"
)

// FriendActions is the complete v1 verb set in table order (the golden and the
// OpenAPI/docs surfaces iterate it — single source of truth).
var FriendActions = []FriendAction{
	FriendActRequest, FriendActAccept, FriendActDecline, FriendActCancel,
	FriendActUnfriend, FriendActBlock, FriendActUnblock,
}

// FriendStates is the complete actor-relative state set in table order.
var FriendStates = []FriendState{
	FriendStranger, FriendPendingOut, FriendPendingIn, FriendAccepted, FriendBlocked,
}

// ErrFriendIllegal is returned by FriendTransition when the action is a known
// verb that is not legal from the current state (e.g. accept with no pending
// request). The caller MUST NOT mutate any edge (VAL-FRIEND-006); handlers map
// it to 409.
var ErrFriendIllegal = errors.New("store: friend action not legal from current state")

// ErrFriendUnknownAction is returned by FriendTransition for a verb outside the
// 7-action v1 table. A NEW verb arrives under a NEW FriendControl
// schema_version (which the ingress log+acks), so an unknown action under v1 is
// a malformed frame; handlers map it to 400.
var ErrFriendUnknownAction = errors.New("store: unknown friend action")

// ErrFriendBadPeer is returned when actor/peer is empty or the actor targets
// itself. Handlers map it to 400.
var ErrFriendBadPeer = errors.New("store: friend peer must be a distinct, non-empty dev_id")

// FriendTransition is the pure, total 7-action state machine — the spine-side
// mirror of social's Transition(cur, action) (social/INTERFACES.md §6). It has
// no side effects and no hidden memory: the next state is a function of
// (cur, action) only. Every (state, action) pair is defined — either a next
// state or an explicit error (table-tested against
// testdata/friend_transition_table.golden).
func FriendTransition(cur FriendState, action FriendAction) (FriendState, error) {
	switch action {
	case FriendActRequest:
		if cur == FriendStranger {
			return FriendPendingOut, nil
		}
	case FriendActAccept:
		if cur == FriendPendingIn {
			return FriendAccepted, nil
		}
	case FriendActDecline:
		if cur == FriendPendingIn {
			return FriendStranger, nil // removes the pending edge
		}
	case FriendActCancel:
		if cur == FriendPendingOut {
			return FriendStranger, nil // withdraws the actor's own request
		}
	case FriendActUnfriend:
		if cur == FriendAccepted {
			return FriendStranger, nil
		}
	case FriendActBlock:
		if cur != FriendBlocked {
			return FriendBlocked, nil // legal from any non-blocked state
		}
	case FriendActUnblock:
		if cur == FriendBlocked {
			return FriendStranger, nil
		}
	default:
		return cur, fmt.Errorf("%w: %q", ErrFriendUnknownAction, action)
	}
	return cur, fmt.Errorf("%w: %s from %s", ErrFriendIllegal, action, cur)
}

// FriendEdgeState is the PERSISTED friends(a,b,state) value. It stays within
// {pending,accepted} — a block never writes here (ADR-T5-4, VAL-FRIEND-008).
type FriendEdgeState string

const (
	// EdgeStatePending is a persisted friends edge awaiting acceptance.
	EdgeStatePending FriendEdgeState = "pending"
	// EdgeStateAccepted is a persisted, mutually-accepted friends edge.
	EdgeStateAccepted FriendEdgeState = "accepted"
)

// FriendEdge is one undirected friends(a,b,state) row. A < B canonically so the
// pair has exactly one row regardless of who acted. RequestedBy records which
// side initiated a pending request (it is what makes pending_out vs pending_in
// derivable; VAL-FRIEND-005 evidence reads it).
type FriendEdge struct {
	A           string          `json:"a"` // canonical: A < B
	B           string          `json:"b"`
	State       FriendEdgeState `json:"state"`
	RequestedBy string          `json:"requested_by,omitempty"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

// FriendApply is the outcome of ApplyFriendAction. Applied=false with a nil
// error means the action was accepted-but-silently-dropped (the target had
// blocked the actor — block privacy, 202-never-resolve): the caller must
// respond exactly as if it had been applied.
type FriendApply struct {
	Applied bool
	State   FriendState // actor-relative state after the call
}

// friendPair returns the pair in canonical (A < B) order — the single source of
// the undirected-edge ordering rule.
func friendPair(a, b string) (string, string) {
	if b < a {
		return b, a
	}
	return a, b
}

// friendKey returns the canonical undirected map key for a dev pair. It builds
// on friendPair so the A<B ordering rule lives in exactly one place.
func friendKey(a, b string) string {
	a, b = friendPair(a, b)
	return a + "\x00" + b
}

// FriendEdge reads the authoritative friends row for a pair (order-insensitive).
// ErrNotFound when the pair has no edge.
func (m *Memory) FriendEdge(ctx context.Context, a, b string) (FriendEdge, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.friends[friendKey(a, b)]
	if !ok {
		return FriendEdge{}, ErrNotFound
	}
	return e, nil
}

// IsBlocked reports whether the directed blocks(blocker,blocked) row exists.
func (m *Memory) IsBlocked(ctx context.Context, blocker, blocked string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.blocks[blocker][blocked]
	return ok, nil
}

// ApplyFriendAction is the sole authoritative friend-edge applier (RES-FRIEND):
// under one lock it derives the actor-relative current state, runs the pure
// FriendTransition table, and persists the result — so concurrent friend-msgs
// serialize and an illegal action leaves no partial write (VAL-FRIEND-005/006).
//
// Block privacy: when the TARGET has already blocked the actor, a request is
// accepted but never resolves (Applied=false, no mutation) — otherwise the
// blocker would see a pending_in row from a peer they blocked, and a rejection
// would let the sender detect the block.
func (m *Memory) ApplyFriendAction(ctx context.Context, actor, peer string, action FriendAction) (FriendApply, error) {
	if actor == "" || peer == "" || actor == peer {
		return FriendApply{}, ErrFriendBadPeer
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	cur := m.friendStateLocked(actor, peer)
	if action == FriendActRequest {
		// Block-drop precedes the Transition table (VAL-FRIEND-013): a request
		// against a target that blocked the actor is silently accepted-and-dropped
		// BEFORE any table evaluation, so no pending edge can ever appear.
		if _, blocked := m.blocks[peer][actor]; blocked {
			return FriendApply{Applied: false, State: cur}, nil
		}
	}
	next, err := FriendTransition(cur, action)
	if err != nil {
		return FriendApply{Applied: false, State: cur}, err
	}
	m.applyFriendStateLocked(actor, peer, next)
	return FriendApply{Applied: true, State: next}, nil
}

// friendStateLocked derives the actor-relative FriendState from the persisted
// relations. The actor's own block overrides (a block drops the pair's friend
// edge, so blocked and an edge cannot coexist); a block AGAINST the actor is
// deliberately invisible here (no blocked_in, ADR-T5-4).
func (m *Memory) friendStateLocked(actor, peer string) FriendState {
	if _, ok := m.blocks[actor][peer]; ok {
		return FriendBlocked
	}
	e, ok := m.friends[friendKey(actor, peer)]
	if !ok {
		return FriendStranger
	}
	if e.State == EdgeStateAccepted {
		return FriendAccepted
	}
	if e.RequestedBy == actor {
		return FriendPendingOut
	}
	return FriendPendingIn
}

// FriendPeerEdge is one row of a dev's AUTHORITATIVE relation read — the
// actor-relative projection backing Substrate.Friends(ctx)->[]Edge
// (VAL-FRIEND-014). State is "pending"/"accepted" straight off the friends
// edge (RequestedBy lets the client derive pending_out vs pending_in), or
// "blocked" for the caller's OWN outgoing block rows only. A block AGAINST
// the caller is never projected — no blocked_in exists anywhere in this view,
// so a blocked dev reads plain stranger (ADR-T5-4, VAL-FRIEND-010).
type FriendPeerEdge struct {
	PeerID      string    `json:"peer_id"`
	State       string    `json:"state"` // "pending" | "accepted" | "blocked" (own block only)
	RequestedBy string    `json:"requested_by,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// FriendEdgesFor returns devID's authoritative edge set sorted by PeerID:
// every friends(a,b,state) row incident to devID plus devID's own directed
// blocks rows. The projection is derived ONLY from server-applied Transition
// results — no client-asserted or stale value can appear in it.
func (m *Memory) FriendEdgesFor(ctx context.Context, devID string) ([]FriendPeerEdge, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []FriendPeerEdge{}
	for _, e := range m.friends {
		var peer string
		switch devID {
		case e.A:
			peer = e.B
		case e.B:
			peer = e.A
		default:
			continue
		}
		out = append(out, FriendPeerEdge{
			PeerID: peer, State: string(e.State), RequestedBy: e.RequestedBy, UpdatedAt: e.UpdatedAt,
		})
	}
	for peer, at := range m.blocks[devID] {
		out = append(out, FriendPeerEdge{PeerID: peer, State: "blocked", UpdatedAt: at})
	}
	sortByID(out, func(e FriendPeerEdge) string { return e.PeerID })
	return out, nil
}

// PurgeDevRelations centrally removes EVERY friend edge incident to devID
// (both directions) and every blocks row in which devID is blocker OR blocked
// — the offboarding purge (RES-FRIEND item 5, VAL-FRIEND-015/016): after a
// dev is revoked no peer's authoritative read still shows it, and no stale
// block row keeps silently dropping messages. Atomic under one lock and
// idempotent (a re-purge counts zero).
func (m *Memory) PurgeDevRelations(ctx context.Context, devID string) (edges, blocks int, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, e := range m.friends {
		if e.A == devID || e.B == devID {
			delete(m.friends, k)
			edges++
		}
	}
	blocks += len(m.blocks[devID]) // devID as blocker
	delete(m.blocks, devID)
	for blocker, set := range m.blocks {
		if _, ok := set[devID]; ok { // devID as blocked
			delete(set, devID)
			blocks++
		}
		if len(set) == 0 {
			delete(m.blocks, blocker)
		}
	}
	return edges, blocks, nil
}

// applyFriendStateLocked persists the transition result. Maps are lazily
// initialized (blobDevs precedent) so this slice composes with concurrent edits
// to the Memory constructor.
func (m *Memory) applyFriendStateLocked(actor, peer string, next FriendState) {
	key := friendKey(actor, peer)
	switch next {
	case FriendPendingOut:
		a, b := friendPair(actor, peer)
		if m.friends == nil {
			m.friends = make(map[string]FriendEdge)
		}
		m.friends[key] = FriendEdge{A: a, B: b, State: EdgeStatePending, RequestedBy: actor, UpdatedAt: m.now()}
	case FriendAccepted:
		e := m.friends[key]
		e.State = EdgeStateAccepted
		e.UpdatedAt = m.now()
		m.friends[key] = e
	case FriendStranger:
		// decline/cancel/unfriend drop the edge; unblock drops the actor's row.
		delete(m.friends, key)
		delete(m.blocks[actor], peer)
	case FriendBlocked:
		if m.blocks == nil {
			m.blocks = make(map[string]map[string]time.Time)
		}
		if m.blocks[actor] == nil {
			m.blocks[actor] = make(map[string]time.Time)
		}
		m.blocks[actor][peer] = m.now()
		// The friend edge (if any) is dropped: friends.state never holds a
		// blocked value (ADR-T5-4), and to the peer this is indistinguishable
		// from an unnotified unfriend.
		delete(m.friends, key)
	}
}
