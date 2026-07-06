package server

// Block-drop-at-ingress (RES-FRIEND item 3, VAL-FRIEND-011/012): at POST
// /v1/outbox, a message whose every recipient has blocked the sender is
// ACCEPTED but never delivered — no messages row is persisted, the recipient's
// inbox never returns it, and no nudge is published — while the response is
// observably indistinguishable from a delivered send: the same accept status
// the normal path uses and the same {seq} body carrying a plausible,
// monotonic, dedupe-stable seq (202-never-resolve; the sender cannot detect
// the block from the response).

import (
	"context"
	"sync"

	"tokenomics/internal/store"
)

// threadSeqReader is the OPTIONAL MessageStore extension the drop ledger uses
// to seed a thread's plausible seq at the real high-water mark, so a dropped
// send into a thread with prior real traffic continues the seq progression
// the sender already observed instead of restarting at 1. A store without it
// degrades to seeding at 0 (first plausible seq = 1).
type threadSeqReader interface {
	ThreadHighWater(ctx context.Context, threadID string) (int64, error)
}

// maxDropKeys bounds each ledger map (P10/P16): the oldest-touched entry is
// evicted at the cap. An evicted envelope-id that is re-sent simply earns a
// fresh plausible seq; an evicted thread reseeds from the real high-water.
const maxDropKeys = 4096

// dropLedger fabricates plausible seqs for silently-dropped sends: per-thread
// monotonic (a probing sender sees the progression a real thread would give)
// and per-envelope-id stable (an at-least-once retry returns the SAME seq,
// exactly like the real dedupe path). It persists nothing — a dropped message
// leaves no server-side row (VAL-FRIEND-011).
//
// Scope: process-local (single-process spine, D-5). Across a restart a
// previously-dropped envelope-id re-earns a fresh plausible seq re-seeded from
// the thread high-water — acceptable for v1 and no stronger a block oracle than
// a restart's other observable effects; revisit if the spine gains a
// multi-process backplane (SEAM-SVC).
type dropLedger struct {
	mu     sync.Mutex
	seq    uint64               // touch counter for eviction ordering
	byUUID map[string]dropEntry // envelope id -> assigned plausible seq
	next   map[string]dropEntry // thread id -> next plausible seq
}

type dropEntry struct {
	seq   int64
	touch uint64
}

func newDropLedger() *dropLedger {
	return &dropLedger{byUUID: make(map[string]dropEntry), next: make(map[string]dropEntry)}
}

// plausibleSeq returns the seq to acknowledge for a dropped (threadID, uuid)
// send, fabricating and remembering a new one when the pair is unseen. seed is
// consulted once per unseen thread for the real high-water mark.
func (l *dropLedger) plausibleSeq(threadID, uuid string, seed func() int64) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	if e, ok := l.byUUID[uuid]; ok {
		e.touch = l.seq
		l.byUUID[uuid] = e
		return e.seq // retry of a dropped send: same seq, like the real dedupe
	}
	n, seeded := l.next[threadID]
	if !seeded {
		n = dropEntry{seq: seed() + 1}
	}
	assigned := n.seq
	l.next[threadID] = dropEntry{seq: assigned + 1, touch: l.seq}
	if len(l.byUUID) >= maxDropKeys {
		evictOldestDrop(l.byUUID)
	}
	l.byUUID[uuid] = dropEntry{seq: assigned, touch: l.seq}
	if len(l.next) > maxDropKeys {
		evictOldestDrop(l.next)
	}
	return assigned
}

func evictOldestDrop(m map[string]dropEntry) {
	var oldestKey string
	oldest := ^uint64(0)
	for k, e := range m {
		if e.touch < oldest {
			oldest, oldestKey = e.touch, k
		}
	}
	if oldestKey != "" {
		delete(m, oldestKey)
	}
}

// blockDropAtIngress reports whether devID's message to threadID must be
// silently dropped — every recipient under the thread grammar has blocked the
// sender — and, when so, fabricates the plausible seq for the response. It is
// evaluated AFTER the normal envelope/kind/thread validation and BEFORE the
// store append, so block-drop precedes any mutation or delivery
// (VAL-FRIEND-011/013) while a blocked sender still sees exactly the
// validation errors an unblocked one would.
func (s *Server) blockDropAtIngress(ctx context.Context, devID, threadID, uuid string) (bool, int64) {
	recipients := 0
	for _, p := range store.ThreadParticipants(threadID) {
		if p == devID {
			continue // the sender's own membership is not a delivery target
		}
		recipients++
		blocked, err := s.store.IsBlocked(ctx, p, devID)
		if err != nil || !blocked {
			// Any reachable recipient means normal delivery (a store error
			// fails open to delivery — never silently drop on infrastructure
			// faults).
			return false, 0
		}
	}
	if recipients == 0 {
		return false, 0
	}
	seq := s.drops.plausibleSeq(threadID, uuid, func() int64 {
		if tsr, ok := s.messages.(threadSeqReader); ok {
			if hw, err := tsr.ThreadHighWater(ctx, threadID); err == nil {
				return hw
			}
		}
		return 0
	})
	return true, seq
}
