package msg

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"time"

	"tokenomics/internal/core/safeio"
)

// Index is the small mutable companion of the append-only log (DESIGN §3.4):
// ALL mutable per-thread state (read cursors, unread counters, dedupe ring,
// outbox refs) lives here, owned solely by the store, and is persisted with
// safeio.WriteConfigFileAtomic (temp-then-rename) so a crash mid-write can
// never leave it half-written (P15, VAL-MSG-015). It is bounded to KB scale
// (thread count + the 4096-UUID ring), so a full rewrite on mark-read /
// cursor advance is cheap (< 5 ms p95 budget, DESIGN §13).
type Index struct {
	SchemaVersion string                `json:"schema_version"` // CurrentSchemaVersion
	Threads       map[string]ThreadMeta `json:"threads"`
	Cursor        int64                 `json:"cursor"`     // server GLOBAL pull cursor (GET since=N; = messages.pull_seq, NOT per-thread seq)
	Outbox        []OutboxRef           `json:"outbox"`     // client_uuids awaiting ack (seq==0); NEVER shed
	SeenUUIDs     []string              `json:"seen_uuids"` // bounded dedupe ring (cap 4096, LRU order, oldest first)
	// LastSyncedAt is stamped by Ingest (the local notion of "last synced");
	// it feeds Badge.LastSyncedAt and the msg_sync_age_s health gauge.
	LastSyncedAt time.Time `json:"last_synced_at,omitzero"`
	// Health persists the observability counters across one-shot CLI runs so
	// msg_*_total counters are cumulative, not per-process (P17). Updated
	// lazily: counters mutate in memory and land on the next index write.
	Health *HealthCounters `json:"health,omitempty"`
	// ChatConsent is the persisted chat-scope state (ADR-M10/M13, CHAT-013/014):
	// nil = never decided (the default-OFF opt-in state), &true = granted,
	// &false = revoked (new gated sends are blocked). See consent.go.
	ChatConsent *bool `json:"chat_consent,omitempty"`
	// PurgeIntent is the DURABLE server-purge intent (CHAT-016): set by Purge,
	// cleared ONLY by the server ack (MarkServerPurged) — it survives the
	// revoke that created it and any later consent re-grant, and it is exempt
	// from the transport revoke no-op (the one send revoke does not block).
	PurgeIntent string `json:"purge_intent,omitempty"`
	// Purge is the two-phase erasure receipt (CHAT-015): LocalDoneAt stamps
	// synchronously; CompletedAt only on the server ack. See purge.go.
	Purge *PurgeReceipt `json:"purge,omitempty"`
}

// ThreadMeta is the per-thread mutable state (DESIGN §3.4). Unread is the
// cached O(1) badge counter: count(inbound-via-Ingest && seq > ReadUpTo) —
// own-sent messages arrive via the outbox path, never Ingest, so they never
// inflate the badge (GRAFT-G2, self-free by construction).
type ThreadMeta struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"` // admin|peer|suggestion|<other> (grammar §3.3 prefix)
	ReadUpTo  int64     `json:"read_up_to"`
	LastSeq   int64     `json:"last_seq"`
	Unread    int       `json:"unread"`
	UpdatedAt time.Time `json:"updated_at"`
}

// OutboxRef records an outbox (seq==0) message awaiting server ack.
type OutboxRef struct {
	ThreadID   string `json:"thread_id"`
	ClientUUID string `json:"client_uuid"`
}

// HealthCounters are the cumulative messaging counters (P17, DESIGN §17 P17
// row). They are process-cheap (incremented under the store lock the mutation
// already holds) and persisted in the index so headless one-shot runs report
// cumulative totals.
type HealthCounters struct {
	EnqueueTotal     int64 `json:"msg_enqueue_total"`
	IngestTotal      int64 `json:"msg_ingest_total"`
	DedupeHitTotal   int64 `json:"msg_dedupe_hit_total"`
	UnknownKindTotal int64 `json:"msg_unknown_kind_total"`
	CompactionTotal  int64 `json:"msg_compaction_total"`
	// BlockFilteredTotal counts inbound messages stored but suppressed from
	// Unread/Badge by the injected BlockFilter (RES-FRIEND, VAL-BLOCK-001/002).
	BlockFilteredTotal int64 `json:"msg_block_filtered_total"`
}

// Badge is the O(1) unread summary the TUI badge and `msg inbox --json` read
// (DESIGN §3.4). Degraded is true when the index had to be rebuilt from the
// log (read cursors lost), so unread counts are conservative estimates.
type Badge struct {
	Total        int            `json:"total"`
	PerThread    map[string]int `json:"per_thread"`
	NewestAt     time.Time      `json:"newest_at"`
	LastSyncedAt time.Time      `json:"last_synced_at"`
	Degraded     bool           `json:"degraded"`
}

// seenRingCap bounds the dedupe UUID ring (DESIGN §8 caps: 4096, LRU).
const seenRingCap = 4096

// newIndex returns an empty current-version index.
func newIndex() Index {
	return Index{
		SchemaVersion: CurrentSchemaVersion,
		Threads:       make(map[string]ThreadMeta),
		Health:        &HealthCounters{},
	}
}

// loadIndex reads the index file. A missing file starts fresh (first run). A
// corrupt or future-versioned index is logged and rebuilt fresh (degraded —
// P13: never fail the whole store over the mutable cache; the log is the
// record of truth). Old versions up-convert in memory; writers always emit
// current (DESIGN §8 forward-only migration).
func loadIndex(name string) (idx Index, degraded bool) {
	path, err := safeio.ConfigPath(name)
	if err != nil {
		log.Printf("msg.Store: index path %q: %v (starting fresh)", name, err)
		return newIndex(), true
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("msg.Store: read index %s: %v (rebuilding)", path, err)
			return newIndex(), true
		}
		return newIndex(), false // first run: nothing to rebuild, not degraded
	}
	var idx0 Index
	if err := json.Unmarshal(data, &idx0); err != nil {
		log.Printf("msg.Store: corrupt index %s: %v (rebuilding from log)", path, err)
		return newIndex(), true
	}
	if idx0.SchemaVersion > CurrentSchemaVersion {
		log.Printf("msg.Store: index %s has future schema_version %q (current %q); rebuilding from log", path, idx0.SchemaVersion, CurrentSchemaVersion)
		return newIndex(), true
	}
	// ≤ current: up-convert in memory; the next write emits current.
	idx0.SchemaVersion = CurrentSchemaVersion
	if idx0.Threads == nil {
		idx0.Threads = make(map[string]ThreadMeta)
	}
	if idx0.Health == nil {
		idx0.Health = &HealthCounters{}
	}
	return idx0, false
}

// saveIndex persists the index atomically (temp-then-rename via
// safeio.WriteConfigFileAtomic, 0600 — P15/§8). This is the ONLY index
// writer; the log is never rewritten here.
func saveIndex(name string, idx Index) error {
	idx.SchemaVersion = CurrentSchemaVersion
	data, err := json.Marshal(idx)
	if err != nil {
		return fmt.Errorf("msg: marshal index: %w", err)
	}
	if _, err := safeio.WriteConfigFileAtomic(name, data, 0o600); err != nil {
		return fmt.Errorf("msg: write index: %w", err)
	}
	return nil
}
