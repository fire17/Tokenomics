package msg

import (
	"fmt"
	"time"

	"tokenomics/internal/core/safeio"
)

// PurgeScope names a purge domain (INTERFACES §2, frozen): "chat" purges the
// messaging bodies+threads (the revoke purge domain — all three gated kinds
// as a unit, ADR-M13/CHAT-014); "all" is the whole store (offboarding).
type PurgeScope string

const (
	// PurgeChat deletes every local message body and thread. The pull cursor
	// and dedupe ring survive so purged content is never silently re-pulled
	// from the server before the server-side erasure completes.
	PurgeChat PurgeScope = "chat"
	// PurgeAll is the offboarding purge: bodies+threads plus all cursors,
	// dedupe state, and counters.
	PurgeAll PurgeScope = "all"
)

// PurgeReceipt is the two-phase erasure receipt (finding #5, Vision §E
// L86-87, CHAT-015): the local delete completes synchronously (LocalDoneAt —
// always stamped), while CompletedAt — the PROVABLE full-erasure stamp (GDPR)
// — is set ONLY once spine acknowledges server-side erasure. An offline
// revoke therefore leaves CompletedAt nil with ServerAcked false: the receipt
// never falsely claims server-side erasure while server data persists.
type PurgeReceipt struct {
	Scope        PurgeScope `json:"scope"`
	DeletedLocal int        `json:"deleted_local"`
	LocalDoneAt  time.Time  `json:"local_done_at"`
	ServerAcked  bool       `json:"server_acked"`
	CompletedAt  *time.Time `json:"completed_at,omitempty"`
}

// Purge runs phase one of the two-phase purge (DESIGN §10, CHAT-015):
// synchronously and unconditionally delete the local bodies+threads, stamp
// LocalDoneAt with ServerAcked=false / CompletedAt=nil, and persist the
// durable PurgeIntent that fires the server-purge signal on the next
// reconnect (CHAT-016 — the intent survives the revoke and any re-grant; only
// the server ack clears it).
//
// Re-running Purge for an already-purged scope is an idempotent no-op
// (CHAT-017): with nothing left to delete, the already-stamped receipt is
// returned unchanged — never re-stamped, never an error.
func (s *Store) Purge(scope PurgeScope) (PurgeReceipt, error) {
	if scope != PurgeChat && scope != PurgeAll {
		return PurgeReceipt{}, fmt.Errorf("msg: unknown purge scope %q (want %q or %q)", scope, PurgeChat, PurgeAll)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	deleted := 0
	for _, recs := range s.records {
		deleted += len(recs)
	}
	if deleted == 0 && s.idx.Purge != nil && s.idx.Purge.Scope == scope {
		// Idempotent re-run: nothing to delete and the receipt for this scope
		// already exists — return it untouched (no double-stamp, CHAT-017).
		return *s.idx.Purge, nil
	}

	// Local synchronous delete: truncate the log atomically and drop every
	// in-memory record, thread, and outbox ref. This is the one place the
	// never-shed outbox invariant yields — the user asked for erasure.
	if _, err := safeio.WriteConfigFileAtomic(s.logName, nil, 0o600); err != nil {
		return PurgeReceipt{}, fmt.Errorf("msg: purge log rewrite: %w", err)
	}
	s.records = make(map[string][]*record)
	s.logBytes = 0
	s.idx.Threads = make(map[string]ThreadMeta)
	s.idx.Outbox = nil
	if scope == PurgeAll {
		// Offboarding: cursors, dedupe ring, and counters go too.
		s.idx.Cursor = 0
		s.idx.SeenUUIDs = nil
		s.seenSet = make(map[string]struct{})
		s.idx.Health = &HealthCounters{}
		s.idx.LastSyncedAt = time.Time{}
	}

	receipt := PurgeReceipt{
		Scope:        scope,
		DeletedLocal: deleted,
		LocalDoneAt:  s.now(),
		ServerAcked:  false,
	}
	s.idx.Purge = &receipt
	s.idx.PurgeIntent = string(scope)
	if err := saveIndex(s.indexName, s.idx); err != nil {
		return PurgeReceipt{}, err
	}
	return receipt, nil
}

// PurgeIntent returns the pending server-purge intent ("" when none). It is
// durable: set by Purge, cleared ONLY by MarkServerPurged (the server ack) —
// never by a consent re-grant (CHAT-016) and never by the transport no-op
// gate (the purge signal is the one send a revoke does not block, CHAT-019).
func (s *Store) PurgeIntent() PurgeScope {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return PurgeScope(s.idx.PurgeIntent)
}

// PurgeState returns a copy of the current purge receipt (nil when no purge
// has ever run).
func (s *Store) PurgeState() *PurgeReceipt {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.idx.Purge == nil {
		return nil
	}
	r := *s.idx.Purge
	return &r
}

// MarkServerPurged runs phase two (CHAT-015): the spine acknowledged
// server-side erasure, so stamp ServerAcked + the provable CompletedAt and
// clear the durable intent. Idempotent: an already-completed receipt is
// returned unchanged (the ack of a retried purge signal never re-stamps).
func (s *Store) MarkServerPurged() (PurgeReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.idx.Purge == nil {
		return PurgeReceipt{}, fmt.Errorf("msg: no purge receipt to acknowledge")
	}
	if s.idx.Purge.ServerAcked && s.idx.Purge.CompletedAt != nil {
		return *s.idx.Purge, nil
	}
	now := s.now()
	s.idx.Purge.ServerAcked = true
	s.idx.Purge.CompletedAt = &now
	s.idx.PurgeIntent = ""
	if err := saveIndex(s.indexName, s.idx); err != nil {
		return PurgeReceipt{}, err
	}
	return *s.idx.Purge, nil
}
