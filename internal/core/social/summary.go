package social

import (
	"strings"

	"tokenomics/internal/core/msg"
)

// SocialSummary is the injected badge-counts payload the TUI reads via a
// SocialCounts() closure — NO SocialSummary field is added to snapshot.Snapshot
// (the layering law: snapshot.SchemaVersion stays "1" and snapshot never imports
// social — VAL-SOC-007). IncomingShares / UnreadChat / FriendPending are DERIVED
// locally because T4's Badge mixes chat+share and cannot supply the split
// (VAL-SOC-008/009/010).
type SocialSummary struct {
	IncomingShares int
	UnreadChat     int
	FriendPending  int
}

// SocialCounts is the RunOptions closure TYPE the TUI binds (VAL-SOC-007). Wiring
// injects a closure returning Summary(...); snapshot itself never imports social.
type SocialCounts func() SocialSummary

// isShareKind reports whether an INBOUND kind is a share — the kinds
// IncomingShares counts (VAL-SOC-008). Social EMITS only KindShare ("share", the
// wire.OutboxKinds member); it still classifies the legacy forward-compat
// "rec-share" alias as a share on receipt so counts stay correct against peers on
// other builds (forward-tolerance).
func isShareKind(kind string) bool { return kind == KindShare || kind == "rec-share" }

// IsShareKind is the exported predicate over the same inbound-share classification
// isShareKind uses, so callers (e.g. the TUI import entry, GAP-002) detect a
// shareable message through ONE definition rather than re-hardcoding the alias.
func IsShareKind(kind string) bool { return isShareKind(kind) }

// Summary derives the social counts from the substrate inbox, the per-thread
// Badge, and the authoritative friend edges:
//
//   - IncomingShares = share-kind messages scanned from the inbox on peer:
//     threads — derived because the Badge cannot separate chat vs share
//     (VAL-SOC-008).
//   - UnreadChat = per-thread Badge total on peer: threads MINUS IncomingShares —
//     the chat-vs-share split, both kinds riding the same peer: thread
//     (VAL-SOC-009), floored at 0.
//   - FriendPending = pending_in edges from the friend read (VAL-SOC-010).
func Summary(inbox []msg.Message, badge msg.Badge, friends []FriendView) SocialSummary {
	var s SocialSummary
	peerPrefix := msg.ThreadKindPeer + ":"
	for _, m := range inbox {
		if isShareKind(m.Kind) && strings.HasPrefix(m.ThreadID, peerPrefix) {
			s.IncomingShares++
		}
	}
	peerUnread := 0
	for thread, n := range badge.PerThread {
		if strings.HasPrefix(thread, peerPrefix) {
			peerUnread += n
		}
	}
	s.UnreadChat = peerUnread - s.IncomingShares
	if s.UnreadChat < 0 {
		s.UnreadChat = 0
	}
	for _, f := range friends {
		if f.State == PendingIn {
			s.FriendPending++
		}
	}
	return s
}
