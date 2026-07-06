package social

import (
	"errors"
	"fmt"
)

// FriendState is the LOCAL-VIEW friend relationship state (VAL-FRIENDSM-001). It
// declares EXACTLY five values and deliberately has NO blocked_in / declined
// value: a viewer whom a peer has blocked sees only Stranger/unreachable, so the
// block DIRECTION is never leaked to the local view (ADR-T5-4).
type FriendState string

// The five local-view friend states (VAL-FRIENDSM-001), in table order.
const (
	Stranger   FriendState = "stranger"
	PendingOut FriendState = "pending_out" // we sent the request
	PendingIn  FriendState = "pending_in"  // peer sent the request
	Accepted   FriendState = "accepted"
	Blocked    FriendState = "blocked" // we blocked the peer
)

// States is the complete local-view state set in table order — the single
// source the enum golden iterates (VAL-FRIENDSM-001).
var States = []FriendState{Stranger, PendingOut, PendingIn, Accepted, Blocked}

// FriendAction is the complete friend-lifecycle vocabulary social OWNS
// (VAL-FRIENDSM-002): exactly seven actions, no more, no fewer.
type FriendAction string

// The seven friend-lifecycle actions (VAL-FRIENDSM-002), in table order.
const (
	ActRequest  FriendAction = "request"
	ActAccept   FriendAction = "accept"
	ActDecline  FriendAction = "decline"
	ActCancel   FriendAction = "cancel"
	ActUnfriend FriendAction = "unfriend"
	ActBlock    FriendAction = "block"
	ActUnblock  FriendAction = "unblock"
)

// Actions is the complete verb set in table order.
var Actions = []FriendAction{ActRequest, ActAccept, ActDecline, ActCancel, ActUnfriend, ActBlock, ActUnblock}

// ErrIllegalAction is returned by Transition for a KNOWN verb that is not legal
// from the current state; the state is returned UNCHANGED (VAL-FRIENDSM-004).
var ErrIllegalAction = errors.New("social: friend action not legal from current state")

// ErrUnknownAction is returned for a verb outside the seven-action v1 table.
var ErrUnknownAction = errors.New("social: unknown friend action")

// Transition is the PURE, TOTAL, deterministic 5x7 friend-state table
// (VAL-FRIENDSM-003). It is the client-side mirror of spine's
// store.FriendTransition (the sole applier) — no I/O, no hidden state, and it
// never panics. Every (state, action) pair returns a deterministic next state or
// an explicit error; on error the INPUT state is returned unchanged
// (VAL-FRIENDSM-004), never a silent no-op or a zero-value state.
func Transition(cur FriendState, a FriendAction) (FriendState, error) {
	switch a {
	case ActRequest:
		if cur == Stranger {
			return PendingOut, nil
		}
	case ActAccept:
		if cur == PendingIn {
			return Accepted, nil
		}
	case ActDecline:
		// decline REMOVES the pending edge -> a re-requestable stranger; there is
		// NO persisted terminal "declined" state (VAL-FRIENDSM-005, ADR-T5-3).
		if cur == PendingIn {
			return Stranger, nil
		}
	case ActCancel:
		if cur == PendingOut {
			return Stranger, nil
		}
	case ActUnfriend:
		if cur == Accepted {
			return Stranger, nil
		}
	case ActBlock:
		// block is legal from ANY non-blocked state (a directed relation).
		if cur != Blocked {
			return Blocked, nil
		}
	case ActUnblock:
		// unblock removes the block -> stranger; it NEVER restores accepted
		// (VAL-FRIENDSM-009).
		if cur == Blocked {
			return Stranger, nil
		}
	default:
		return cur, fmt.Errorf("%w: %q", ErrUnknownAction, a)
	}
	return cur, fmt.Errorf("%w: %s from %s", ErrIllegalAction, a, cur)
}
