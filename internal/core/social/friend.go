package social

import (
	"fmt"

	"tokenomics/internal/core/msg"
)

// SetFriend emits a SINGLE kind:"friend-msg" carrying the marshalled
// FriendControl via Substrate.Send (VAL-FRIENDSM-008). social is NEVER the
// friend-state authority: the pure Transition table is applied SERVER-SIDE by
// spine (the sole applier); this call does NOT self-mutate the authoritative
// edge — the local mirror only reconciles from a server sync round-trip. The
// frame rides the peer:<a>+<b> thread so the pair's control + chat stay on one
// thread. From / ClientUUID are stamped by the DI Enqueue layer (core is
// identity-free); the message carries the marshalled FriendControl verbatim.
func (s *Social) SetFriend(peer string, action FriendAction) error {
	if peer == "" || peer == s.Self {
		return fmt.Errorf("social: friend action needs a distinct, non-self peer")
	}
	fc := NewFriendControl(action, peer)
	body, err := fc.Marshal()
	if err != nil {
		return err
	}
	m := msg.Message{
		SchemaVersion: msg.CurrentSchemaVersion,
		ThreadID:      msg.PeerThread(s.Self, peer),
		Kind:          "friend-msg",
		EnvelopeV:     "1",
		Body:          body,
	}
	return s.Sub.Send(m)
}

// LocalState returns the actor-relative FriendState for peer from the
// authoritative friend-edge read, defaulting to Stranger when the peer is absent
// (an unreachable/blocked-by-peer view surfaces as Stranger — the block
// direction is never leaked, VAL-FRIENDSM-001). This is a read-only mirror; it
// is never the authority.
func (s *Social) LocalState(peer string) (FriendState, error) {
	friends, err := s.Sub.Friends()
	if err != nil {
		return Stranger, err
	}
	for _, f := range friends {
		if f.Peer == peer {
			return f.State, nil
		}
	}
	if s.Blocks != nil && s.Blocks.IsBlocked(peer) {
		return Blocked, nil
	}
	return Stranger, nil
}
