package social

import (
	"fmt"

	"tokenomics/internal/core/msg"
)

// Chat enqueues a free-form chat message to a friend on the peer:<a>+<b> thread
// via the substrate (VAL-SOC-001). It reuses T4's SendMessage closure and the
// existing "chat" kind — social defines NO parallel Chat* send path
// (VAL-SOC-002, P12). The send is REFUSED (explicit error, zero outbound) when
// the target is not an accepted friend, is self, or is blocked (VAL-SOC-003);
// this client-side IsAcceptedFriend check is a UX fast-path — spine independently
// re-checks at ingress. A queue-cap error from the substrate surfaces explicitly
// (never silently dropped — VAL-SOC-006).
func (s *Social) Chat(peer, text string) error {
	if err := s.canAddress(peer); err != nil {
		return err
	}
	if err := s.Sub.SendMessage(msg.PeerThread(s.Self, peer), "chat", msg.SealedBody{Text: text}); err != nil {
		return fmt.Errorf("social: chat send failed: %w", err)
	}
	return nil
}

// canAddress is the shared send-time guard for chat + share (VAL-SOC-003): the
// peer must be a distinct, non-blocked, accepted friend. It is a fast-path only;
// spine re-checks at ingress.
func (s *Social) canAddress(peer string) error {
	if peer == "" || peer == s.Self {
		return fmt.Errorf("social: cannot address self")
	}
	if s.Blocks != nil && s.Blocks.IsBlocked(peer) {
		return fmt.Errorf("social: peer %q is blocked", peer)
	}
	ok, err := s.IsAcceptedFriend(peer)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("social: %q is not an accepted friend", peer)
	}
	return nil
}

// IsAcceptedFriend reports whether peer is an accepted friend per the
// authoritative friend-edge read — the UX fast-path for VAL-SOC-003.
func (s *Social) IsAcceptedFriend(peer string) (bool, error) {
	friends, err := s.Sub.Friends()
	if err != nil {
		return false, err
	}
	for _, f := range friends {
		if f.Peer == peer {
			return f.State == Accepted, nil
		}
	}
	return false, nil
}
