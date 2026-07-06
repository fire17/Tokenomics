package social

import (
	"sync"

	"tokenomics/internal/core/msg"
)

// BlockList is the LOCAL block mirror: the set of peers the actor has blocked. It
// is an OFFLINE ENFORCEMENT COMPLEMENT (P14) — never the authority (spine's
// blocks rows are), reconciled from the authoritative read on sync. It powers
// (a) read-time inbound filtering (VAL-FRIENDSM-010) and (b) the BlockFilter
// predicate handed to T4's filter-at-ingest hook so a blocked peer's inbound is
// still stored (log+ack) but never advances Unread/Badge (VAL-FRIENDSM-011).
type BlockList struct {
	mu      sync.RWMutex
	blocked map[string]bool
}

// NewBlockList returns an empty local block mirror.
func NewBlockList() *BlockList { return &BlockList{blocked: make(map[string]bool)} }

// Block adds peer to the local mirror.
func (b *BlockList) Block(peer string) {
	b.mu.Lock()
	b.blocked[peer] = true
	b.mu.Unlock()
}

// Unblock removes peer from the local mirror.
func (b *BlockList) Unblock(peer string) {
	b.mu.Lock()
	delete(b.blocked, peer)
	b.mu.Unlock()
}

// Reconcile REPLACES the mirror wholesale from an authoritative set — the next
// sync overwrites the mirror from the server edge (VAL-FRIENDSM-013/014).
func (b *BlockList) Reconcile(peers []string) {
	next := make(map[string]bool, len(peers))
	for _, p := range peers {
		next[p] = true
	}
	b.mu.Lock()
	b.blocked = next
	b.mu.Unlock()
}

// IsBlocked reports whether peer is on the local block mirror.
func (b *BlockList) IsBlocked(peer string) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.blocked[peer]
}

// BlockFilter is the predicate T5 hands to T4's filter-at-ingest hook: it reports
// whether an inbound Message.From is a blocked peer, so the record is still
// stored (log+ack) but does NOT advance Unread/Badge (VAL-FRIENDSM-011, closes
// the "victim sees nothing" counter gap).
func (b *BlockList) BlockFilter(m msg.Message) bool { return b.IsBlocked(m.From) }

// FilterInbox drops inbound messages whose From is a blocked peer at READ TIME,
// enforcing the block offline without the server (VAL-FRIENDSM-010). It returns a
// fresh slice and never mutates the input.
func (b *BlockList) FilterInbox(in []msg.Message) []msg.Message {
	out := make([]msg.Message, 0, len(in))
	for _, m := range in {
		if !b.IsBlocked(m.From) {
			out = append(out, m)
		}
	}
	return out
}
