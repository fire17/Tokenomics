package msg

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"sort"

	"tokenomics/internal/core/safeio"
)

// CompactIfNeeded runs threshold-triggered compaction (DESIGN §8, P10): the
// append-only log is rewritten atomically ONLY when a bound is actually
// crossed — a thread past the per-thread cap, the log past the 64 MB total
// cap, or expired (90-day retention) records present — and NEVER per message
// (the hot path stays O(1) appends; VAL-MSG-014/017). It is called at Load
// and is safe to call from an idle tick. Returns whether a compaction ran.
//
// Prune rules:
//   - retention: records older than the retention window are dropped;
//   - per-thread cap: only the newest perThreadCap records of a thread are
//     kept;
//   - total cap: while the log exceeds totalCapBytes, the oldest-updated
//     thread's records are trimmed (oldest-thread trim);
//   - outbox records (seq==0, awaiting ack) are NEVER shed by any rule — the
//     chat never-shed invariant (P16) outranks every bound.
//
// After pruning, each affected thread's Unread is recomputed from the
// surviving records under its (monotonically preserved, never rewound)
// ReadUpTo cursor (finding #9), thread LastSeq knowledge is retained for seq
// dedupe, the log is rewritten via safeio.WriteConfigFileAtomic
// (temp-then-rename), and the index is persisted in the same breath.
func (s *Store) CompactIfNeeded() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.needsCompactionLocked() {
		return false, nil
	}
	if err := s.compactLocked(); err != nil {
		return false, err
	}
	return true, nil
}

// needsCompactionLocked checks the compaction thresholds (size / count /
// expiry). It is O(records) in the worst case (the expiry scan) but runs only
// off the hot path (Load / idle tick), never per append.
func (s *Store) needsCompactionLocked() bool {
	if s.logBytes > s.totalCapBytes {
		return true
	}
	cutoff := s.now().Add(-s.retention)
	for _, recs := range s.records {
		if len(recs) > s.perThreadCap {
			return true
		}
		for _, r := range recs {
			if !r.m.At.IsZero() && r.m.At.Before(cutoff) && !r.m.Unsent() {
				return true
			}
		}
	}
	return false
}

// compactLocked prunes and atomically rewrites the log + index.
func (s *Store) compactLocked() error {
	cutoff := s.now().Add(-s.retention)

	// 1. Retention + per-thread cap, per thread. Unsent (seq==0) records are
	// exempt from every prune rule (never shed).
	for threadID, recs := range s.records {
		kept := recs[:0:0]
		for _, r := range recs {
			if r.m.Unsent() || r.m.At.IsZero() || !r.m.At.Before(cutoff) {
				kept = append(kept, r)
			}
		}
		if over := len(kept) - s.perThreadCap; over > 0 {
			// Keep the newest records (append order), always keeping unsent.
			trimmed := make([]*record, 0, s.perThreadCap)
			drop := over
			for _, r := range kept {
				if drop > 0 && !r.m.Unsent() {
					drop--
					continue
				}
				trimmed = append(trimmed, r)
			}
			kept = trimmed
		}
		s.records[threadID] = kept
	}

	// 2. Total cap: oldest-thread trim (by UpdatedAt) until under the cap.
	total := func() int64 {
		var n int64
		for _, recs := range s.records {
			for _, r := range recs {
				n += r.size
			}
		}
		return n
	}
	if total() > s.totalCapBytes {
		type age struct {
			id string
			at int64
		}
		order := make([]age, 0, len(s.records))
		for id := range s.records {
			order = append(order, age{id, s.idx.Threads[id].UpdatedAt.UnixNano()})
		}
		sort.Slice(order, func(i, j int) bool { return order[i].at < order[j].at })
		for _, o := range order {
			if total() <= s.totalCapBytes {
				break
			}
			kept := s.records[o.id][:0:0]
			for _, r := range s.records[o.id] {
				if r.m.Unsent() {
					kept = append(kept, r)
				}
			}
			s.records[o.id] = kept
		}
	}

	// 3. Rewrite the log atomically (deterministic order: thread id, then
	// append order) and refresh the size accounting.
	var buf bytes.Buffer
	var newBytes int64
	for _, threadID := range s.sortedThreadIDsLocked() {
		for _, r := range s.records[threadID] {
			data, err := json.Marshal(r.m)
			if err != nil {
				return fmt.Errorf("msg: compact marshal: %w", err)
			}
			buf.Write(data)
			buf.WriteByte('\n')
			r.size = int64(len(data) + 1)
			newBytes += r.size
		}
		if len(s.records[threadID]) == 0 {
			delete(s.records, threadID)
		}
	}
	if _, err := safeio.WriteConfigFileAtomic(s.logName, buf.Bytes(), 0o600); err != nil {
		return fmt.Errorf("msg: compact rewrite: %w", err)
	}
	s.logBytes = newBytes

	// 4. Recompute Unread per thread from survivors (ReadUpTo preserved,
	// never rewound — finding #9); keep metadata (LastSeq dedupe knowledge,
	// thread continuity) even for fully-trimmed threads.
	for threadID, meta := range s.idx.Threads {
		meta.Unread = s.countUnread(threadID, meta.ReadUpTo)
		s.idx.Threads[threadID] = meta
	}
	s.idx.Health.CompactionTotal++
	if err := saveIndex(s.indexName, s.idx); err != nil {
		return err
	}
	log.Printf("msg.Store: compacted log to %d bytes (compaction #%d)", newBytes, s.idx.Health.CompactionTotal)
	return nil
}
