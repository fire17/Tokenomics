package msg

import "time"

// Health is the messaging observability block (P17, DESIGN §17 P17 row): the
// named cumulative counters plus point-in-time gauges. It is SAMPLED LAZILY —
// computed only inside this call, on demand, for the headless
// `msg inbox --json` health block and structured logs. It must never be
// computed inside a TUI View()/render path (the health_guard test pins that);
// the counters themselves are O(1) increments already paid by the mutating
// operations.
type Health struct {
	// Cumulative counters (persisted in the index across one-shot runs).
	EnqueueTotal     int64 `json:"msg_enqueue_total"`
	IngestTotal      int64 `json:"msg_ingest_total"`
	DedupeHitTotal   int64 `json:"msg_dedupe_hit_total"`
	UnknownKindTotal int64 `json:"msg_unknown_kind_total"`
	CompactionTotal  int64 `json:"msg_compaction_total"`
	// BlockFilteredTotal counts inbound stored-but-badge-suppressed messages
	// (the RES-FRIEND BlockFilter hook, VAL-BLOCK-001/002).
	BlockFilteredTotal int64 `json:"msg_block_filtered_total"`
	// Gauges sampled at call time.
	QueueDepth  int `json:"msg_queue_depth"`  // outbox records awaiting ack
	UnreadTotal int `json:"msg_unread_total"` // badge total
	// SyncAgeS is now − Badge.LastSyncedAt in seconds (the "last synced Nh
	// ago" surface); -1 when the store has never synced.
	SyncAgeS float64 `json:"msg_sync_age_s"`
	// BadgeRecomputeMS times the badge recompute (the O(1) index-resident
	// counter sum behind Unread) in milliseconds, sampled LAZILY inside this
	// call — never on a render/hot path (W-MSG-NOTIFY). A regression off the
	// O(1) path (e.g. an accidental log scan) surfaces here.
	BadgeRecomputeMS float64 `json:"msg_badge_recompute_ms"`
}

// Health samples the observability block. Lazy and off the hot path: nothing
// here is precomputed per render; callers (the headless CLI, a future
// structured-log tick) invoke it explicitly.
func (s *Store) Health() Health {
	s.mu.RLock()
	defer s.mu.RUnlock()
	h := Health{
		EnqueueTotal:       s.idx.Health.EnqueueTotal,
		IngestTotal:        s.idx.Health.IngestTotal,
		DedupeHitTotal:     s.idx.Health.DedupeHitTotal,
		UnknownKindTotal:   s.idx.Health.UnknownKindTotal,
		CompactionTotal:    s.idx.Health.CompactionTotal,
		BlockFilteredTotal: s.idx.Health.BlockFilteredTotal,
		QueueDepth:         len(s.idx.Outbox),
		SyncAgeS:           -1,
	}
	start := time.Now()
	h.UnreadTotal = s.badgeLocked().Total
	h.BadgeRecomputeMS = float64(time.Since(start).Nanoseconds()) / 1e6
	if !s.idx.LastSyncedAt.IsZero() {
		h.SyncAgeS = s.now().Sub(s.idx.LastSyncedAt).Seconds()
	}
	return h
}
