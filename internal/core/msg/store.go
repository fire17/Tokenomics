package msg

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"tokenomics/internal/core/safeio"
)

// Default store file names inside the tool's config dir (DESIGN §8:
// ~/.config/tokenomics/, honoring $XDG_CONFIG_HOME, 0600).
const (
	StoreName = "messages.ndjson"
	IndexName = "messages-index.json"
)

// Store caps (DESIGN §8/§13, P10). They are fields on the store (seeded from
// these defaults) so bound-behavior tests can exercise the mechanisms without
// generating 64 MB of fixtures; production stores always run the defaults.
const (
	defaultPerThreadCap  = 1000            // messages kept per thread (server parity)
	defaultTotalCapBytes = int64(64 << 20) // 64 MB total store cap, oldest-thread trim
	defaultRetention     = 90 * 24 * time.Hour
	defaultOutboxCap     = 1000 // Enqueue refuses (never sheds) beyond this (P16)
)

// record is the store's internal per-message envelope. inbound marks a record
// applied via Ingest — the provenance bit behind the self-free unread rule
// (GRAFT-G2): only inbound records can count toward Unread. On load it is
// re-derived from the disk invariant "persisted seq ≥ 1 ⟺ written by Ingest"
// (own-sent records persist with seq 0; server acks are in-memory only).
// size is the NDJSON line length (with newline) feeding the 64 MB cap math.
type record struct {
	m       *Message
	inbound bool
	size    int64
}

// Store is the local message store (DESIGN §8 ndjsonStore, the DEFAULT
// candidate): an append-only NDJSON log (O(1) line-atomic appends, never
// rewritten on the hot path) plus the small atomic-rewrite Index owning all
// mutable state. Both files live inside the tool's config dir via safeio
// (escape-guarded: can never write into ~/.claude or ~/.codex).
type Store struct {
	mu      sync.RWMutex
	records map[string][]*record // thread_id -> records, append order

	logName   string // config-relative NDJSON log name
	indexName string // config-relative index name
	idx       Index
	seenSet   map[string]struct{} // O(1) view of idx.SeenUUIDs
	degraded  bool                // index was rebuilt from the log (cursors lost)
	logBytes  int64               // current log size (loaded + appended)

	// bound knobs (defaults above; narrowed only by bound-behavior tests)
	perThreadCap  int
	totalCapBytes int64
	retention     time.Duration
	outboxCap     int

	// blockFilter is the RES-FRIEND filter-at-ingest hook (VAL-BLOCK-001..003):
	// nil ⇒ allow-all (every inbound counts). See block.go.
	blockFilter BlockFilter

	now func() time.Time // injected clock (P19)
}

// OpenStore opens or creates the NDJSON store named by the config-relative
// log name (usually StoreName). The index name is derived by replacing the
// ".ndjson" suffix with "-index.json". Load tolerates old schema versions
// (up-convert), skips future versions and corrupt lines (skip + log, P13/P20),
// and runs threshold-triggered compaction (DESIGN §8 — detected at Load, never
// per message).
func OpenStore(name string) (*Store, error) {
	if !strings.HasSuffix(name, ".ndjson") {
		return nil, fmt.Errorf("msg: store name %q must end in .ndjson", name)
	}
	// The log is appended with O_CREATE but never MkdirAll (append is the hot
	// path); ensure the confined config dir exists ONCE at open, so the first
	// write on a fresh machine (an Ingest append precedes any index rewrite)
	// cannot fail on the missing directory.
	if _, err := safeio.EnsureConfigDir(); err != nil {
		return nil, fmt.Errorf("msg: %w", err)
	}
	idx, degraded := loadIndex(strings.TrimSuffix(name, ".ndjson") + "-index.json")
	s := &Store{
		records:       make(map[string][]*record),
		logName:       name,
		indexName:     strings.TrimSuffix(name, ".ndjson") + "-index.json",
		idx:           idx,
		seenSet:       make(map[string]struct{}, len(idx.SeenUUIDs)),
		degraded:      degraded,
		perThreadCap:  defaultPerThreadCap,
		totalCapBytes: defaultTotalCapBytes,
		retention:     defaultRetention,
		outboxCap:     defaultOutboxCap,
		now:           time.Now,
	}
	for _, u := range idx.SeenUUIDs {
		s.seenSet[u] = struct{}{}
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	if _, err := s.CompactIfNeeded(); err != nil {
		// Compaction failure never blocks opening: the log is intact, only
		// pruning is deferred (P13).
		log.Printf("msg.Store: compaction at load: %v", err)
	}
	return s, nil
}

// load reads the NDJSON log and reconciles the index against it. Corrupt or
// partially-written (crash-truncated) lines are skipped with a log line and
// never lose the surrounding records (P13, VAL-MSG-015); future
// schema_version records are skipped (P20); old versions up-convert.
func (s *Store) load() error {
	path, err := safeio.ConfigPath(s.logName)
	if err != nil {
		return fmt.Errorf("msg: store path: %w", err)
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			s.reconcileIndex()
			return nil // first run
		}
		return fmt.Errorf("msg: open store: %w", err)
	}
	defer f.Close()

	// bufio.Reader (not Scanner) so an oversized hostile line degrades to a
	// skip instead of aborting the whole load (the >16MB-line lesson).
	r := bufio.NewReader(f)
	lineNum := 0
	endsWithNewline := true
	for {
		line, readErr := r.ReadBytes('\n')
		if len(line) > 0 {
			lineNum++
			s.loadLine(line, lineNum)
			s.logBytes += int64(len(line))
			endsWithNewline = line[len(line)-1] == '\n'
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				return fmt.Errorf("msg: read store: %w", readErr)
			}
			break
		}
	}
	if lineNum > 0 && !endsWithNewline {
		// Crash-truncated trailing line (VAL-MSG-015): terminate it once so
		// the NEXT append starts a fresh line instead of gluing onto the
		// partial record (which would corrupt that new record too).
		if err := s.appendLogLine([]byte("\n")); err != nil {
			return fmt.Errorf("msg: repair truncated trailing line: %w", err)
		}
		s.logBytes++
	}
	s.reconcileIndex()
	return nil
}

// loadLine parses one NDJSON line into the in-memory map. Skip rules per
// P13/P20: corrupt → skip+log; future schema_version → skip+log; old →
// up-convert in memory (writers emit current).
func (s *Store) loadLine(line []byte, lineNum int) {
	trimmed := strings.TrimSpace(string(line))
	if trimmed == "" {
		return
	}
	var m Message
	if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
		log.Printf("msg.Store: skipping corrupt line %d: %v", lineNum, err)
		return
	}
	if m.SchemaVersion > CurrentSchemaVersion {
		log.Printf("msg.Store: skipping line %d with future schema_version %q (current: %s)", lineNum, m.SchemaVersion, CurrentSchemaVersion)
		return
	}
	if m.SchemaVersion < CurrentSchemaVersion {
		m.SchemaVersion = CurrentSchemaVersion // up-convert (P20)
	}
	s.records[m.ThreadID] = append(s.records[m.ThreadID], &record{
		m:       &m,
		inbound: m.Seq >= 1, // disk invariant: only Ingest persists seq ≥ 1
		size:    int64(len(line)),
	})
}

// reconcileIndex aligns the loaded index with the log: threads present in the
// log get metadata (created fresh when the index lacks them), stale metadata
// for vanished threads is dropped, and the outbox refs are rebuilt from the
// log's seq==0 records (the log is the record of truth; the index is the
// mutable cache). On a degraded (rebuilt) index, read cursors are lost, so
// every inbound record counts as unread — conservative, surfaced via
// Badge.Degraded — and the dedupe ring is re-seeded from the log's UUIDs.
func (s *Store) reconcileIndex() {
	for threadID, recs := range s.records {
		meta, ok := s.idx.Threads[threadID]
		if !ok {
			meta = ThreadMeta{ID: threadID, Kind: ThreadKind(threadID)}
		}
		for _, r := range recs {
			if r.m.Seq > meta.LastSeq {
				meta.LastSeq = r.m.Seq
			}
			if r.m.At.After(meta.UpdatedAt) {
				meta.UpdatedAt = r.m.At
			}
		}
		if !ok || s.degraded {
			meta.Unread = s.countUnread(threadID, meta.ReadUpTo)
		}
		s.idx.Threads[threadID] = meta
	}
	for threadID := range s.idx.Threads {
		if _, ok := s.records[threadID]; !ok {
			delete(s.idx.Threads, threadID)
		}
	}
	s.idx.Outbox = s.idx.Outbox[:0]
	for threadID, recs := range s.records {
		for _, r := range recs {
			if r.m.Unsent() {
				s.idx.Outbox = append(s.idx.Outbox, OutboxRef{ThreadID: threadID, ClientUUID: r.m.ClientUUID})
			}
			if s.degraded && r.inbound && r.m.ClientUUID != "" {
				s.addSeenUUIDLocked(r.m.ClientUUID)
			}
			// idx.Cursor is NOT rebuilt from per-thread Seq: it is the server's
			// GLOBAL pull cursor (messages.pull_seq), which the log does not carry.
			// A non-degraded load keeps its persisted value; a degraded rebuild
			// leaves it 0 and re-pulls from scratch — the per-thread LastSeq +
			// UUID-ring dedupe make that re-pull loss-free and dup-free
			// (VAL-MSG-CURSOR-001).
		}
	}
	sort.Slice(s.idx.Outbox, func(i, j int) bool {
		a, b := s.idx.Outbox[i], s.idx.Outbox[j]
		if a.ThreadID != b.ThreadID {
			return a.ThreadID < b.ThreadID
		}
		return a.ClientUUID < b.ClientUUID
	})
}

// countUnread recomputes a thread's unread counter from its in-memory records
// (GRAFT-G2 definition: inbound-via-Ingest with seq above the read cursor).
func (s *Store) countUnread(threadID string, readUpTo int64) int {
	n := 0
	for _, r := range s.records[threadID] {
		if r.inbound && r.m.Seq > readUpTo {
			n++
		}
	}
	return n
}

// addSeenUUIDLocked adds a UUID to the bounded dedupe ring (cap 4096, oldest
// evicted first). Caller holds the write lock (or is inside load).
func (s *Store) addSeenUUIDLocked(uuid string) {
	if _, dup := s.seenSet[uuid]; dup {
		return
	}
	s.idx.SeenUUIDs = append(s.idx.SeenUUIDs, uuid)
	s.seenSet[uuid] = struct{}{}
	for len(s.idx.SeenUUIDs) > seenRingCap {
		delete(s.seenSet, s.idx.SeenUUIDs[0])
		s.idx.SeenUUIDs = s.idx.SeenUUIDs[1:]
	}
}

// appendLogLine appends raw bytes to the NDJSON log via safeio.ConfigPath +
// O_APPEND|O_CREATE|O_WRONLY 0600 — the exact DESIGN §8 shipping shape. The
// ConfigPath escape guard is preserved (can never write into ~/.claude or
// ~/.codex) while the DEFAULT ndjsonStore stays independent of the
// safeio.AppendConfigFile primitive, which remains the segmentStore
// candidate's seam (VAL-QUEUE-009, RES-21).
func (s *Store) appendLogLine(line []byte) error {
	path, err := safeio.ConfigPath(s.logName)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(line); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// appendToDisk appends a single NDJSON line through the safeio escape guard
// (O_APPEND, 0600 — line-atomic, O(1), never a rewrite: VAL-MSG-015/017).
// It returns the line size for the cap accounting.
func (s *Store) appendToDisk(m *Message) (int64, error) {
	data, err := json.Marshal(m)
	if err != nil {
		return 0, fmt.Errorf("msg: marshal message: %w", err)
	}
	line := make([]byte, 0, len(data)+1)
	line = append(line, data...)
	line = append(line, '\n')
	if err := s.appendLogLine(line); err != nil {
		return 0, fmt.Errorf("msg: append message: %w", err)
	}
	return int64(len(line)), nil
}

// Append adds a message to the store and persists it as a single NDJSON line
// (O(1), no index write — the raw hot-path primitive under Enqueue and the
// tests' record seeder). It does not run the Validate cheap-gate and never
// touches Unread; use Enqueue for the gated outbox path and Ingest for
// inbound. Returns the persisted message.
func (s *Store) Append(m *Message) (*Message, error) {
	if m.SchemaVersion == "" {
		m.SchemaVersion = CurrentSchemaVersion
	}
	size, err := s.appendToDisk(m)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applyRecordLocked(&record{m: m, size: size})
	return m, nil
}

// applyRecordLocked inserts an already-persisted record into the in-memory
// map and refreshes the thread metadata (LastSeq/UpdatedAt/Kind — never
// Unread; unread is the Ingest path's business). Caller holds the write lock.
func (s *Store) applyRecordLocked(r *record) {
	threadID := r.m.ThreadID
	s.records[threadID] = append(s.records[threadID], r)
	s.logBytes += r.size
	meta, ok := s.idx.Threads[threadID]
	if !ok {
		meta = ThreadMeta{ID: threadID, Kind: ThreadKind(threadID)}
	}
	if r.m.Seq > meta.LastSeq {
		meta.LastSeq = r.m.Seq
	}
	// idx.Cursor is the SERVER's global pull cursor (messages.pull_seq), a
	// distinct namespace from per-thread seq — it is advanced ONLY by
	// AdvanceCursor(serverNext), never derived from a message's per-thread Seq
	// (which restarts at 1 per thread and would corrupt the cursor). See the
	// server-side pull key in internal/store (VAL-MSG-CURSOR-001).
	at := r.m.At
	if at.IsZero() {
		at = s.now()
	}
	if at.After(meta.UpdatedAt) {
		meta.UpdatedAt = at
	}
	s.idx.Threads[threadID] = meta
	if r.m.Unsent() {
		s.idx.Outbox = append(s.idx.Outbox, OutboxRef{ThreadID: threadID, ClientUUID: r.m.ClientUUID})
	}
}

// Enqueue is the gated send path (DESIGN §5.1): it stamps defaults
// (schema_version, envelope_v "1", a fresh ClientUUID, local provisional At),
// forces the Seq==0 unsent sentinel, runs the Validate cheap-gate, REFUSES at
// the outbox cap with an explicit error (chat is never silently shed — P16),
// and appends the record O(1). It returns the client UUID awaiting server ack.
func (s *Store) Enqueue(m Message) (string, error) {
	if m.SchemaVersion == "" {
		m.SchemaVersion = CurrentSchemaVersion
	}
	if m.EnvelopeV == "" {
		m.EnvelopeV = "1"
	}
	if m.ClientUUID == "" {
		m.ClientUUID = newClientUUID()
	}
	if m.At.IsZero() {
		m.At = s.now() // provisional; the server At is authoritative (P14)
	}
	m.Seq = 0
	if err := m.Validate(); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Revoked chat consent hard-blocks new gated-kind writes at the raw store
	// layer too (CHAT-020, DESIGN §10) — the opt-in default (never-decided ⇒
	// prompt) is enforced by Send, the product path (consent.go).
	if err := s.chatConsentBlockedLocked(m.Kind); err != nil {
		return "", err
	}
	if len(s.idx.Outbox) >= s.outboxCap {
		return "", fmt.Errorf("msg: outbox at cap (%d messages awaiting ack) — refusing send, retry after sync (never shed)", s.outboxCap)
	}
	size, err := s.appendToDiskLocked(&m)
	if err != nil {
		return "", err
	}
	s.applyRecordLocked(&record{m: &m, size: size})
	s.idx.Health.EnqueueTotal++
	// Persist the outbox ref + counter (one atomic KB-scale index write; the
	// LOG is never rewritten). On failure the record is already in the log —
	// a retry with the same client UUID dedupes downstream (at-least-once).
	if err := saveIndex(s.indexName, s.idx); err != nil {
		return "", err
	}
	return m.ClientUUID, nil
}

// Ingest applies inbound server messages (DESIGN §5.1/§6): per message it
// runs the cheap-gate (256 KB cap + Validate — P16 defense-in-depth at the
// ingest end too), dedupes on client_uuid (bounded 4096 ring) and on the
// per-thread monotonic seq (msg_dedupe_hit_total), counts-and-ACCEPTS unknown
// kinds (log+ack, stored opaquely — P20, msg_unknown_kind_total), appends the
// record, and advances Unread for badge-notifying kinds above the read cursor.
// It stamps LastSyncedAt and persists the index ONCE per batch (the cursor
// advance — an atomic KB-scale rewrite, never a log rewrite). It returns how
// many messages were applied; a rejected message is skipped (first error
// returned) without failing the rest of the batch.
func (s *Store) Ingest(ms []Message) (applied int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var firstErr error
	for i := range ms {
		m := ms[i]
		if m.Seq < 1 {
			if firstErr == nil {
				firstErr = fmt.Errorf("msg: ingest requires a server seq ≥ 1 (got %d)", m.Seq)
			}
			continue
		}
		if m.SchemaVersion == "" {
			m.SchemaVersion = CurrentSchemaVersion
		}
		// Kind-specific ingest normalizer + guard (VAL-SUGGEST-003): runs on
		// the decoded envelope_v "1" body BEFORE the Validate cheap-gate,
		// mirroring the send path where NormalizeAuthored precedes Validate.
		// A decode failure falls through — Validate below reports it. Sealed
		// ("2") bodies are not visible here and skip the hook.
		if ks, ok := Resolve(m.Kind); ok && ks.NormalizeIngest != nil && m.EnvelopeV != "2" {
			if sb, dErr := DecodeBody(m.EnvelopeV, m.Body); dErr == nil {
				if nErr := ks.NormalizeIngest(&m, &sb); nErr != nil {
					if firstErr == nil {
						firstErr = fmt.Errorf("msg: ingest kind %q: %w", m.Kind, nErr)
					}
					continue
				}
				body, mErr := json.Marshal(sb)
				if mErr != nil {
					if firstErr == nil {
						firstErr = fmt.Errorf("msg: re-marshal normalized %q body: %w", m.Kind, mErr)
					}
					continue
				}
				m.Body = body
			}
		}
		if vErr := m.Validate(); vErr != nil {
			if firstErr == nil {
				firstErr = vErr
			}
			continue
		}
		meta, ok := s.idx.Threads[m.ThreadID]
		if !ok {
			meta = ThreadMeta{ID: m.ThreadID, Kind: ThreadKind(m.ThreadID)}
		}
		// Dedupe (P15): the client-UUID ring catches replays across threads;
		// the per-thread monotonic seq catches re-pulls of already-applied
		// spans (the server assigns strictly increasing seq per thread).
		if _, dup := s.seenSet[m.ClientUUID]; (m.ClientUUID != "" && dup) || m.Seq <= meta.LastSeq {
			s.idx.Health.DedupeHitTotal++
			continue
		}
		ks, known := Resolve(m.Kind)
		if !known {
			s.idx.Health.UnknownKindTotal++
			log.Printf("msg.Store: ingesting unknown kind %q opaquely (update to view — P20)", m.Kind)
		}
		size, dErr := s.appendToDiskLocked(&m)
		if dErr != nil {
			if firstErr == nil {
				firstErr = dErr
			}
			continue
		}
		s.applyRecordLocked(&record{m: &m, inbound: true, size: size})
		meta = s.idx.Threads[m.ThreadID]
		// Block filter-at-ingest (RES-FRIEND, VAL-BLOCK-001/002): a filtered
		// message is STORED (log+ack discipline, above) but never advances
		// Unread/Badge — storage and counting are decoupled. nil ⇒ allow-all.
		blocked := s.blockFilter != nil && s.blockFilter(m)
		if blocked {
			s.idx.Health.BlockFilteredTotal++
		}
		// Unknown kinds badge too — the "N new messages this version can't
		// display" promise needs a visible nudge (DESIGN §4).
		if !blocked && (!known || ks.NotifyBadge) && m.Seq > meta.ReadUpTo {
			meta.Unread++
		}
		s.idx.Threads[m.ThreadID] = meta
		if m.ClientUUID != "" {
			s.addSeenUUIDLocked(m.ClientUUID)
		}
		s.idx.Health.IngestTotal++
		applied++
	}
	s.idx.LastSyncedAt = s.now()
	if err := saveIndex(s.indexName, s.idx); err != nil && firstErr == nil {
		firstErr = err
	}
	return applied, firstErr
}

// appendToDiskLocked mirrors appendToDisk for callers already holding the
// write lock (the disk write itself needs no lock — O_APPEND is line-atomic —
// but keeping one code path per lock level keeps the accounting honest).
func (s *Store) appendToDiskLocked(m *Message) (int64, error) {
	return s.appendToDisk(m)
}

// MarkRead advances a thread's read cursor to uptoSeq (DESIGN §5.1):
// monotonic (a lower/equal cursor is an idempotent no-op) and persisted via
// ONE atomic index rewrite (< 5 ms p95 budget — VAL-MSG-018). Unread is
// recomputed from the thread's inbound records under the new cursor.
func (s *Store) MarkRead(threadID string, uptoSeq int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	meta, ok := s.idx.Threads[threadID]
	if !ok {
		return fmt.Errorf("msg: thread %q not found", threadID)
	}
	if uptoSeq <= meta.ReadUpTo {
		return nil // idempotent; the cursor never rewinds
	}
	meta.ReadUpTo = uptoSeq
	meta.Unread = s.countUnread(threadID, uptoSeq)
	s.idx.Threads[threadID] = meta
	return saveIndex(s.indexName, s.idx)
}

// Unread returns the O(1) badge (DESIGN §3.4): cached per-thread counters
// summed from the index — never a log scan. Degraded marks a rebuilt index
// (read cursors lost; counts are conservative).
func (s *Store) Unread() (Badge, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.badgeLocked(), nil
}

func (s *Store) badgeLocked() Badge {
	b := Badge{
		PerThread:    make(map[string]int, len(s.idx.Threads)),
		LastSyncedAt: s.idx.LastSyncedAt,
		Degraded:     s.degraded,
	}
	for id, meta := range s.idx.Threads {
		if meta.Unread > 0 {
			b.PerThread[id] = meta.Unread
			b.Total += meta.Unread
		}
		if meta.UpdatedAt.After(b.NewestAt) {
			b.NewestAt = meta.UpdatedAt
		}
	}
	return b
}

// Threads lists the per-thread metadata, most recently updated first
// (DESIGN §5.1).
func (s *Store) Threads() ([]ThreadMeta, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ThreadMeta, 0, len(s.idx.Threads))
	for _, meta := range s.idx.Threads {
		out = append(out, meta)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Inbox returns all messages in the given thread, in append order.
func (s *Store) Inbox(threadID string) []*Message {
	s.mu.RLock()
	defer s.mu.RUnlock()
	recs := s.records[threadID]
	result := make([]*Message, len(recs))
	for i, r := range recs {
		result[i] = r.m
	}
	return result
}

// InboxSince returns the thread's messages with Seq > sinceSeq (the
// DESIGN §5.1 since-cursor read; unsent local records, Seq 0, are excluded).
func (s *Store) InboxSince(threadID string, sinceSeq int64) []*Message {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var result []*Message
	for _, r := range s.records[threadID] {
		if r.m.Seq > sinceSeq {
			result = append(result, r.m)
		}
	}
	return result
}

// Outbox returns all unsent messages (Seq == 0) across all threads, in order.
func (s *Store) Outbox() []*Message {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var result []*Message
	for _, threadID := range s.sortedThreadIDsLocked() {
		for _, r := range s.records[threadID] {
			if r.m.Unsent() {
				result = append(result, r.m)
			}
		}
	}
	return result
}

// sortedThreadIDsLocked returns thread ids in deterministic order.
func (s *Store) sortedThreadIDsLocked() []string {
	ids := make([]string, 0, len(s.records))
	for id := range s.records {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// UpdateSeq updates the Seq of a message (on server ack). The message must already
// be in the store. This updates the in-memory record but does NOT rewrite the
// NDJSON file (the server record is the authority; the store is local working
// state). The acked message leaves the in-memory outbox refs; it stays the
// outbox-path's record, so it never counts toward Unread (GRAFT-G2).
func (s *Store) UpdateSeq(threadID string, seq int64, newSeq int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, ok := s.records[threadID]
	if !ok {
		return fmt.Errorf("msg: thread %q not found", threadID)
	}
	for _, r := range recs {
		if r.m.Seq == seq {
			r.m.Seq = newSeq
			if seq == 0 && newSeq != 0 {
				s.dropOutboxRefLocked(threadID, r.m.ClientUUID)
				meta := s.idx.Threads[threadID]
				if newSeq > meta.LastSeq {
					meta.LastSeq = newSeq
					s.idx.Threads[threadID] = meta
				}
			}
			return nil
		}
	}
	return fmt.Errorf("msg: message with seq %d not found in thread %q", seq, threadID)
}

// dropOutboxRefLocked removes one outbox ref on ack.
func (s *Store) dropOutboxRefLocked(threadID, clientUUID string) {
	for i, ref := range s.idx.Outbox {
		if ref.ThreadID == threadID && ref.ClientUUID == clientUUID {
			s.idx.Outbox = append(s.idx.Outbox[:i], s.idx.Outbox[i+1:]...)
			return
		}
	}
}

// Cursor returns the highest inbox seq pulled so far — the since=N value the
// sync driver hands GET /v1/inbox (DESIGN §11, VAL-QUEUE-005).
func (s *Store) Cursor() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.idx.Cursor
}

// AdvanceCursor advances the pull cursor to the server-returned next value
// and persists it (one atomic index write). A lower or equal value is an
// idempotent no-op — the cursor never rewinds, so an already-seen span is
// never re-fetched (P7, VAL-QUEUE-005). The server's next is authoritative:
// it can sit past records the ingest deduped (e.g. our own acked sends), which
// per-record accounting alone would never advance over.
func (s *Store) AdvanceCursor(next int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if next <= s.idx.Cursor {
		return nil
	}
	s.idx.Cursor = next
	return saveIndex(s.indexName, s.idx)
}

// outboxSnapshot returns value copies of every unsent (seq==0) record in
// deterministic order — the coalesced Push batch (VAL-QUEUE-005). Copies are
// handed out so the transport can marshal them lock-free while the store
// keeps mutating.
func (s *Store) outboxSnapshot() []Message {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Message
	for _, threadID := range s.sortedThreadIDsLocked() {
		for _, r := range s.records[threadID] {
			if r.m.Unsent() {
				out = append(out, *r.m)
			}
		}
	}
	return out
}

// applyAcks applies server acks to outbox records (VAL-QUEUE-001): each ack
// sets the server seq on the matching unsent record (matched by client UUID —
// the idempotency key), drops its outbox ref, and adds the UUID to the dedupe
// ring so the authoritative pull echoing our own message back is an idempotent
// no-op. The thread's LastSeq is deliberately NOT advanced here: an ack can
// carry a seq PAST not-yet-pulled peer messages in the same thread, and
// advancing LastSeq would make the per-thread seq dedupe silently drop those
// peers' messages on the next pull (loss — P14 forbids it). One atomic index
// write per batch.
func (s *Store) applyAcks(acks []Ack) error {
	if len(acks) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range acks {
		for _, r := range s.records[a.ThreadID] {
			if r.m.ClientUUID == a.ClientUUID && r.m.Unsent() {
				r.m.Seq = a.Seq
				s.dropOutboxRefLocked(a.ThreadID, a.ClientUUID)
				if a.ClientUUID != "" {
					s.addSeenUUIDLocked(a.ClientUUID)
				}
				break
			}
		}
	}
	return saveIndex(s.indexName, s.idx)
}
