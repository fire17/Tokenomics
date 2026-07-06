package social

import "tokenomics/internal/core/msg"

// FriendView is the local-view projection of one AUTHORITATIVE friend edge as
// read back from the substrate (Substrate.Friends): the peer id and the
// actor-relative FriendState. It is the shape SocialSummary and the offline
// friend mirror consume (VAL-SOC-010, VAL-FRIENDSM-013).
type FriendView struct {
	Peer  string
	State FriendState
}

// Substrate is the NARROW view of the T4 messaging + friend-edge substrate that
// the social lane depends on (dependency-inverted so tests inject a fake). The
// concrete implementation is wired in the DI layer over msg.Store + the spine
// friend-edge read; social never constructs it.
//
//   - Send delivers a fully-formed outbox Message (social controls the top-level
//     Rec projection for shares) — the low-level path.
//   - SendMessage composes a message on a thread from (kind, body), stamping
//     From in the DI layer — the high-level chat path (reuses T4's RunOptions
//     SendMessage closure, VAL-SOC-002).
//   - Inbox returns the locally-stored inbound messages, used to DERIVE the
//     share/chat split T4's Badge cannot supply (VAL-SOC-008).
//   - Friends returns the authoritative friend-edge read projected to the local
//     view (VAL-SOC-010, backs the offline mirror in VAL-FRIENDSM-013).
type Substrate interface {
	Send(m msg.Message) error
	SendMessage(threadID, kind string, body msg.SealedBody) error
	Inbox() []msg.Message
	Friends() ([]FriendView, error)
}

// Social is the client-side social lane: it wraps a Substrate plus the acting
// dev's OWN id (Self) and the anti-abuse Config, and offers the friend / chat /
// share / summary operations. Self is supplied by the DI layer — social never
// derives identity itself (the sole authority is the server-stamped Message.From).
type Social struct {
	Sub  Substrate
	Self string
	Cfg  Config
	// Blocks is the LOCAL block mirror (an OFFLINE enforcement complement, never
	// the authority — VAL-FRIENDSM-010/013).
	Blocks *BlockList
}

// New builds a Social over the given substrate for dev self with default config.
func New(sub Substrate, self string) *Social {
	return &Social{Sub: sub, Self: self, Cfg: DefaultConfig(), Blocks: NewBlockList()}
}
