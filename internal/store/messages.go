package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver (no cgo; static binary)

	"tokenomics/internal/core/safeio"
	"tokenomics/internal/wire"
)

// MessageStore is the dev-agent TRANSPORT persistence seam consumed by the
// /v1/inbox and /v1/outbox routes (VAL-PROTO-001/002/004). It assigns a
// server-authoritative per-thread seq, dedupes on the client UUID, keeps Body
// encrypted at rest, and bounds each thread by count + age. MessageDB is the
// SQLite implementation; a Postgres backend is a drop-in behind this interface.
type MessageStore interface {
	// Append ingests one message carried by an Envelope. It assigns a
	// server-authoritative per-thread Seq (≥1, monotonic, never reused), stamps a
	// server-authoritative At, encrypts Body at rest, and DEDUPES on ClientUUID:
	// a re-Append of the same ClientUUID returns the SAME seq and writes no new
	// row (RES-11c, at-least-once). The returned message carries the assigned Seq
	// and At.
	Append(ctx context.Context, m wire.Message) (stored wire.Message, err error)

	// Since returns the messages in devID's threads AFTER the global pull cursor
	// `since`, in ascending global pull order (per-thread seq order is preserved
	// within each thread), decrypted, plus the Next cursor to continue from. The
	// cursor is a GLOBALLY-monotonic pull key (messages.pull_seq), NOT the
	// per-thread seq: a single scalar cursor compared to per-thread seq would mask
	// a thread whose newest seq sits below another thread's advanced cursor, and
	// page-overflow would skip other threads' lower-seq rows (VAL-MSG-CURSOR-001).
	// Next is the last pull_seq consumed, or `since` for an empty page. limit ≤0
	// uses a default page size. The pull path is authoritative so no state is lost
	// if an SSE nudge is missed (RES-16, VAL-PROTO-001).
	Since(ctx context.Context, devID string, since int64, limit int) (page []wire.Message, next int64, err error)

	// Close releases the database handle.
	Close() error
}

// Retention bounds (VAL-PROTO-004, P10/P16): each thread keeps at most
// MaxPerThread messages on a MaxAge rolling DELETE window. The server At is
// authoritative for both ordering and eviction.
const (
	MaxPerThread    = 1000
	MaxAge          = 90 * 24 * time.Hour
	defaultPageSize = 500
)

// MessageDB is the SQLite-backed MessageStore. Body is stored AES-GCM ciphertext
// (opaque at rest — the E2E seam, VAL-PROTO-004); a per-thread monotonic
// high-water counter (thread_seq) guarantees seq is never reused even after
// retention evicts the low end. A SECOND, fleet-global high-water (pull_high_water
// → messages.pull_seq) supplies the inbox pull cursor: globally unique and
// monotonic, it is the key /v1/inbox pages over so no lagging thread is ever
// masked (VAL-MSG-CURSOR-001). A single open connection serializes writes so a
// concurrent Append never trips SQLITE_BUSY (v1 single-process; the Postgres
// seam relaxes this).
type MessageDB struct {
	db     *sql.DB
	cipher *blobCipher
	nowFn  func() time.Time

	// maxAge is the LIVE retention window override in nanoseconds (VAL-ORG-005B,
	// mission-003): 0 means "the MaxAge default". It is read inside evict on every
	// append — so a running server's window MOVES the moment SetMaxAge is called —
	// and atomic because Append runs on request goroutines while the org-settings
	// wiring (W-ORG) calls SetMaxAge from another.
	maxAge atomic.Int64
}

// SetMaxAge overrides the rolling message-retention window at runtime. d ≤ 0
// restores the MaxAge default. Safe for concurrent use; takes effect on the next
// append-driven eviction (the window is re-read live, never cached per-append).
func (s *MessageDB) SetMaxAge(d time.Duration) {
	if d <= 0 {
		s.maxAge.Store(0)
		return
	}
	s.maxAge.Store(int64(d))
}

// maxAgeWindow returns the retention window in effect: the live override when
// set, else the MaxAge package default (keeping the const the DEFAULT so the
// existing retention tests and VAL-PROTO-004 hold unchanged).
func (s *MessageDB) maxAgeWindow() time.Duration {
	if v := s.maxAge.Load(); v > 0 {
		return time.Duration(v)
	}
	return MaxAge
}

// OpenMessageDB opens (creating if absent) the messages database at path with a
// 32-byte at-rest encryption key. path may be ":memory:" for tests, or a file
// path for the server binary. The key is the SEAM-KMS injection point.
func OpenMessageDB(path string, key []byte) (*MessageDB, error) {
	c, err := newBlobCipher(key)
	if err != nil {
		return nil, err
	}
	// Create the DB file 0600 BEFORE the driver opens it so a local non-owner can
	// never read the at-rest data file (VAL-SEC-009). The in-memory path is exempt.
	if path != ":memory:" && !strings.HasPrefix(path, "file::memory:") {
		if err := safeio.CreatePrivate(path); err != nil {
			return nil, err
		}
	}
	// busy_timeout guards the rare reader/writer overlap; a single open conn keeps
	// writes serial so seq assignment is race-free.
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := initMessageSchema(db); err != nil {
		db.Close()
		return nil, err
	}
	// WAL creates -wal/-shm sidecars on first write; tighten them (and the main
	// file, in case the driver relaxed the mode) to 0600 too (VAL-SEC-009). A
	// not-yet-created sidecar is fine — ChmodPrivate no-ops on an absent path — so
	// a non-nil error here means chmod FAILED on a file that EXISTS: the at-rest
	// encrypted DB (or a sidecar) could be left group/world-readable. That is a
	// security-hardening failure and must not be swallowed (VAL-SEC-009).
	if path != ":memory:" && !strings.HasPrefix(path, "file::memory:") {
		for _, p := range []string{path, path + "-wal", path + "-shm"} {
			if err := safeio.ChmodPrivate(p); err != nil {
				db.Close()
				return nil, fmt.Errorf("store: harden message db permissions (%s): %w", p, err)
			}
		}
	}
	return &MessageDB{db: db, cipher: c, nowFn: time.Now}, nil
}

// SetNow overrides the clock (tests: seed old rows to exercise the 90d window).
// Not safe to call concurrently with use.
func (s *MessageDB) SetNow(fn func() time.Time) { s.nowFn = fn }

func (s *MessageDB) now() time.Time { return s.nowFn() }

// Close releases the database handle.
func (s *MessageDB) Close() error { return s.db.Close() }

func initMessageSchema(db *sql.DB) error {
	const schema = `
CREATE TABLE IF NOT EXISTS messages (
  thread_id      TEXT    NOT NULL,
  seq            INTEGER NOT NULL,
  pull_seq       INTEGER NOT NULL,  -- GLOBAL monotonic pull cursor key (distinct from per-thread seq)
  from_id        TEXT    NOT NULL,
  at_unixnano    INTEGER NOT NULL,
  kind           TEXT    NOT NULL,
  envelope_v     TEXT    NOT NULL,
  schema_version TEXT    NOT NULL,
  body           BLOB    NOT NULL,  -- AES-GCM ciphertext (opaque at rest)
  client_uuid    TEXT    NOT NULL,
  PRIMARY KEY (thread_id, seq)
);
CREATE UNIQUE INDEX IF NOT EXISTS ux_messages_client_uuid ON messages(client_uuid);
CREATE INDEX IF NOT EXISTS ix_messages_at ON messages(at_unixnano);
-- Per-thread monotonic high-water. next_seq only ever increases, so a seq is
-- never reused even after retention evicts the oldest rows.
CREATE TABLE IF NOT EXISTS thread_seq (
  thread_id TEXT    PRIMARY KEY,
  next_seq  INTEGER NOT NULL
);
-- Single-row GLOBAL pull-sequence high-water (VAL-MSG-CURSOR-001). next_pull_seq
-- only ever increases — exactly the monotonic guarantee thread_seq gives per
-- thread, but fleet-global — so a scalar inbox cursor compared to
-- messages.pull_seq is globally unique and never reused, even after retention
-- eviction. Unlike per-thread seq (which restarts at 1 per thread), pull_seq can
-- therefore never mask a thread whose seq sits below another thread's cursor.
CREATE TABLE IF NOT EXISTS pull_high_water (
  id            INTEGER PRIMARY KEY CHECK (id = 0),
  next_pull_seq INTEGER NOT NULL
);`
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	return migratePullSeq(db)
}

// migratePullSeq brings a pre-existing (old-schema) messages table up to the
// global pull_seq cursor scheme (VAL-MSG-CURSOR-001) and is a no-op on a fresh
// DB. When the pull_seq column is absent it is added and every existing row is
// assigned a UNIQUE, monotonic pull_seq in a deterministic, order-preserving
// pass (chronological, then thread_id, then per-thread seq — a stable global
// delivery order). The unique pull_seq index and the high-water seed then apply
// to fresh and migrated databases alike; the high-water is seeded ONCE to
// MAX(pull_seq)+1 so future appends continue strictly above every backfilled row.
func migratePullSeq(db *sql.DB) error {
	has, err := hasColumn(db, "messages", "pull_seq")
	if err != nil {
		return err
	}
	if !has {
		// Add the column (existing rows transiently share the 0 default), then
		// backfill each to its 1-based rank in the stable global order BEFORE the
		// unique index is created (the transient 0-collisions would otherwise
		// reject it). The temp map keeps the rewrite O(n log n) rather than a
		// correlated O(n²).
		if _, err := db.Exec(`ALTER TABLE messages ADD COLUMN pull_seq INTEGER NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("store: add pull_seq column: %w", err)
		}
		if _, err := db.Exec(`
CREATE TEMP TABLE _pull_backfill(rid INTEGER PRIMARY KEY, rn INTEGER NOT NULL);
INSERT INTO _pull_backfill(rid, rn)
  SELECT rowid, ROW_NUMBER() OVER (ORDER BY at_unixnano ASC, thread_id ASC, seq ASC)
    FROM messages;
UPDATE messages SET pull_seq = (SELECT rn FROM _pull_backfill WHERE rid = messages.rowid);
DROP TABLE _pull_backfill;`); err != nil {
			return fmt.Errorf("store: backfill pull_seq: %w", err)
		}
	}
	if _, err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS ux_messages_pull_seq ON messages(pull_seq)`); err != nil {
		return fmt.Errorf("store: pull_seq index: %w", err)
	}
	if _, err := db.Exec(`
INSERT INTO pull_high_water(id, next_pull_seq)
SELECT 0, COALESCE((SELECT MAX(pull_seq) FROM messages), 0) + 1
WHERE NOT EXISTS (SELECT 1 FROM pull_high_water WHERE id = 0)`); err != nil {
		return fmt.Errorf("store: seed pull high-water: %w", err)
	}
	return nil
}

// hasColumn reports whether table has a column named col (PRAGMA table_info).
func hasColumn(db *sql.DB, table, col string) (bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid, notnull, pk int
			name, ctype      string
			dflt             sql.NullString
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == col {
			return true, nil
		}
	}
	return false, rows.Err()
}

// Append implements MessageStore.
func (s *MessageDB) Append(ctx context.Context, m wire.Message) (wire.Message, error) {
	if m.ThreadID == "" {
		return wire.Message{}, errors.New("store: message thread_id required")
	}
	if m.ClientUUID == "" {
		return wire.Message{}, errors.New("store: message client_uuid required (dedupe key)")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return wire.Message{}, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit

	// ---- Dedupe on client UUID (RES-11c, at-least-once) --------------------
	var (
		dThread string
		dSeq    int64
		dAt     int64
	)
	err = tx.QueryRowContext(ctx,
		`SELECT thread_id, seq, at_unixnano FROM messages WHERE client_uuid = ?`,
		m.ClientUUID).Scan(&dThread, &dSeq, &dAt)
	switch {
	case err == nil:
		// Identical re-send: same seq, no new row.
		m.Seq = dSeq
		m.ThreadID = dThread
		m.At = time.Unix(0, dAt).UTC()
		return m, tx.Commit()
	case errors.Is(err, sql.ErrNoRows):
		// fall through to insert
	default:
		return wire.Message{}, err
	}

	// ---- Assign server-authoritative per-thread seq (monotonic) ------------
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO thread_seq(thread_id, next_seq) VALUES(?, 1)
		 ON CONFLICT(thread_id) DO NOTHING`, m.ThreadID); err != nil {
		return wire.Message{}, err
	}
	var seq int64
	if err := tx.QueryRowContext(ctx,
		`SELECT next_seq FROM thread_seq WHERE thread_id = ?`, m.ThreadID).Scan(&seq); err != nil {
		return wire.Message{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE thread_seq SET next_seq = next_seq + 1 WHERE thread_id = ?`, m.ThreadID); err != nil {
		return wire.Message{}, err
	}

	// ---- Assign the GLOBALLY-monotonic pull_seq (VAL-MSG-CURSOR-001) --------
	// A single fleet-global high-water, distinct from per-thread seq, assigned in
	// the same serialized Append tx. It is the key the /v1/inbox scalar cursor
	// pages over: globally unique and monotonic (never reused, even past retention
	// eviction), so a thread whose per-thread seq is low can never be masked by
	// another thread's advanced cursor. A deduped re-Append (handled above)
	// returns without reaching here, so it consumes no pull_seq.
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO pull_high_water(id, next_pull_seq) VALUES(0, 1)
		 ON CONFLICT(id) DO NOTHING`); err != nil {
		return wire.Message{}, err
	}
	var pullSeq int64
	if err := tx.QueryRowContext(ctx,
		`SELECT next_pull_seq FROM pull_high_water WHERE id = 0`).Scan(&pullSeq); err != nil {
		return wire.Message{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE pull_high_water SET next_pull_seq = next_pull_seq + 1 WHERE id = 0`); err != nil {
		return wire.Message{}, err
	}

	// ---- Encrypt Body at rest + insert -------------------------------------
	ct, err := s.cipher.seal(m.Body)
	if err != nil {
		return wire.Message{}, err
	}
	at := s.now().UTC()
	schemaVer := m.SchemaVersion
	if schemaVer == "" {
		schemaVer = "1"
	}
	envV := m.EnvelopeV
	if envV == "" {
		envV = "1"
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO messages(thread_id, seq, pull_seq, from_id, at_unixnano, kind, envelope_v, schema_version, body, client_uuid)
		 VALUES(?,?,?,?,?,?,?,?,?,?)`,
		m.ThreadID, seq, pullSeq, m.From, at.UnixNano(), m.Kind, envV, schemaVer, ct, m.ClientUUID); err != nil {
		return wire.Message{}, err
	}

	if err := s.evict(ctx, tx, m.ThreadID, at); err != nil {
		return wire.Message{}, err
	}
	if err := tx.Commit(); err != nil {
		return wire.Message{}, err
	}

	m.Seq = seq
	m.At = at
	m.SchemaVersion = schemaVer
	m.EnvelopeV = envV
	return m, nil
}

// evict enforces the retention bounds inside the append transaction: the 90d
// rolling age window (fleet-wide) and the 1000-per-thread count cap (this
// thread). Deletion only ever removes the OLDEST rows, so the per-thread
// high-water counter — and thus seq monotonicity — is preserved (VAL-PROTO-004).
func (s *MessageDB) evict(ctx context.Context, tx *sql.Tx, threadID string, now time.Time) error {
	// Rolling DELETE window (server At authoritative): the live org-settings
	// override when set, else the MaxAge 90d default (VAL-ORG-005B).
	cutoff := now.Add(-s.maxAgeWindow()).UnixNano()
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM messages WHERE at_unixnano < ?`, cutoff); err != nil {
		return err
	}
	// 1000-per-thread cap: keep the newest MaxPerThread by seq.
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM messages
		 WHERE thread_id = ?
		   AND seq <= (SELECT MAX(seq) FROM messages WHERE thread_id = ?) - ?`,
		threadID, threadID, MaxPerThread); err != nil {
		return err
	}
	return nil
}

// Since implements MessageStore. It resolves devID's threads (see
// threadHasParticipant), returns those messages with pull_seq > since — the
// GLOBAL pull cursor, ordered by ascending pull_seq (which preserves per-thread
// seq order within each thread) — decrypts Body, and computes the Next cursor
// from pull_seq. Ordering/paging by the global pull_seq (not per-thread seq) is
// what makes the scalar cursor loss-free across many threads (VAL-MSG-CURSOR-001).
func (s *MessageDB) Since(ctx context.Context, devID string, since int64, limit int) ([]wire.Message, int64, error) {
	if limit <= 0 {
		limit = defaultPageSize
	}
	// Prefilter in SQL by the two thread shapes a dev can belong to, then confirm
	// peer participation exactly in Go (the "+"-join grammar).
	adminThread := ThreadAdmin(devID)
	peerLike := "peer:%" + devID + "%"
	rows, err := s.db.QueryContext(ctx,
		`SELECT thread_id, seq, pull_seq, from_id, at_unixnano, kind, envelope_v, schema_version, body, client_uuid
		   FROM messages
		  WHERE pull_seq > ?
		    AND (thread_id = ? OR thread_id LIKE ?)
		  ORDER BY pull_seq ASC`,
		since, adminThread, peerLike)
	if err != nil {
		return nil, since, err
	}
	defer rows.Close()

	page := make([]wire.Message, 0, min(limit, 64))
	next := since
	for rows.Next() {
		var (
			m    wire.Message
			at   int64
			ct   []byte
			tid  string
			pseq int64
		)
		if err := rows.Scan(&tid, &m.Seq, &pseq, &m.From, &at, &m.Kind, &m.EnvelopeV, &m.SchemaVersion, &ct, &m.ClientUUID); err != nil {
			return nil, since, err
		}
		m.ThreadID = tid
		// Rows arrive in strictly ascending pull_seq, so once we advance next past
		// a row every row with pull_seq ≤ next has been examined — the invariant
		// that lets a scalar cursor be complete. A LIKE false-positive is not this
		// dev's message and (participation being a stable pure function of the
		// thread id) never will be, so advancing past it drops nothing.
		if !threadHasParticipant(tid, devID) {
			if pseq > next {
				next = pseq
			}
			continue
		}
		pt, err := s.cipher.open(ct)
		if err != nil {
			return nil, since, fmt.Errorf("store: decrypt message body: %w", err)
		}
		m.At = time.Unix(0, at).UTC()
		m.Body = pt
		page = append(page, m)
		if pseq > next {
			next = pseq
		}
		if len(page) >= limit {
			break // stop after appending; next = this row's pull_seq resumes cleanly
		}
	}
	if err := rows.Err(); err != nil {
		return nil, since, err
	}
	return page, next, nil
}

// ThreadHighWater returns threadID's last assigned seq (0 when the thread has
// never assigned one). The block-drop ingress reads it to seed a PLAUSIBLE seq
// for a silently-dropped send, so a blocked sender's {seq} response continues
// the thread's real progression and stays indistinguishable from a delivered
// one (VAL-FRIEND-012). It is deliberately NOT part of the MessageStore
// interface — the server type-asserts it and degrades gracefully when an
// alternate store lacks it.
func (s *MessageDB) ThreadHighWater(ctx context.Context, threadID string) (int64, error) {
	var next int64
	err := s.db.QueryRowContext(ctx,
		`SELECT next_seq FROM thread_seq WHERE thread_id = ?`, threadID).Scan(&next)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, nil
	case err != nil:
		return 0, err
	}
	return next - 1, nil
}

// ThreadAdmin is the admin thread id for a dev (thread grammar admin:<dev>).
func ThreadAdmin(devID string) string { return "admin:" + devID }

// ThreadPeer is the canonical peer thread id for two devs, order-independent
// (peer:<a>+<b> with a,b sorted so both sides derive the same id).
func ThreadPeer(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return "peer:" + a + "+" + b
}

// threadHasParticipant reports whether devID is a participant of threadID under
// the thread grammar: admin:<dev> (the dev), peer:<a>+<b> (either dev). A
// suggestion:<slug> thread is org-scoped and belongs to no single dev's inbox.
func threadHasParticipant(threadID, devID string) bool {
	switch {
	case strings.HasPrefix(threadID, "admin:"):
		return strings.TrimPrefix(threadID, "admin:") == devID
	case strings.HasPrefix(threadID, "peer:"):
		for _, p := range strings.Split(strings.TrimPrefix(threadID, "peer:"), "+") {
			if p == devID {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// ThreadParticipants returns the dev ids that should receive an inbox nudge for
// threadID (its members under the thread grammar). admin:<dev> yields the dev;
// peer:<a>+<b> yields both. Used to fan an inbox event to the right agents.
func ThreadParticipants(threadID string) []string {
	switch {
	case strings.HasPrefix(threadID, "admin:"):
		return []string{strings.TrimPrefix(threadID, "admin:")}
	case strings.HasPrefix(threadID, "peer:"):
		parts := strings.Split(strings.TrimPrefix(threadID, "peer:"), "+")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if p != "" {
				out = append(out, p)
			}
		}
		return out
	default:
		return nil
	}
}
