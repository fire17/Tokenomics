package store_test

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

func msgKey() []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(0x11 ^ (i * 5))
	}
	return k
}

func openTempMessages(t *testing.T) (*store.MessageDB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "messages.db")
	db, err := store.OpenMessageDB(path, msgKey())
	if err != nil {
		t.Fatalf("OpenMessageDB: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db, path
}

func appendMsg(t *testing.T, db *store.MessageDB, thread, uuid, body string) wire.Message {
	t.Helper()
	stored, err := db.Append(context.Background(), wire.Message{
		ThreadID:   thread,
		From:       "dev-alice",
		Kind:       wire.KindChat,
		Body:       []byte(body),
		ClientUUID: uuid,
	})
	if err != nil {
		t.Fatalf("Append(%s): %v", uuid, err)
	}
	return stored
}

// TestMessages_SeqMonotonic_AndAtAuthoritative proves the store assigns a
// per-thread seq starting at 1, strictly increasing, with a server-authoritative
// At (VAL-PROTO-004 seq clause).
func TestMessages_SeqMonotonic_AndAtAuthoritative(t *testing.T) {
	db, _ := openTempMessages(t)
	base := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)
	db.SetNow(func() time.Time { return base })

	thread := store.ThreadAdmin("dev-alice")
	for i := 1; i <= 5; i++ {
		stored := appendMsg(t, db, thread, fmt.Sprintf("uuid-%d", i), fmt.Sprintf("hello-%d", i))
		if stored.Seq != int64(i) {
			t.Fatalf("append %d: seq = %d, want %d", i, stored.Seq, i)
		}
		if !stored.At.Equal(base) {
			t.Fatalf("append %d: At = %v, want server-authoritative %v", i, stored.At, base)
		}
	}

	// A second thread starts its own seq at 1 (per-thread, independent).
	other := store.ThreadPeer("dev-alice", "dev-bob")
	if s := appendMsg(t, db, other, "uuid-other", "hey").Seq; s != 1 {
		t.Fatalf("second thread first seq = %d, want 1", s)
	}
}

// TestMessages_Dedupe proves at-least-once + client-UUID dedupe: a re-Append of
// the same ClientUUID returns the SAME seq and writes no duplicate row
// (VAL-PROTO-002 / RES-11c at the store surface).
func TestMessages_Dedupe(t *testing.T) {
	db, path := openTempMessages(t)
	thread := store.ThreadAdmin("dev-alice")

	first := appendMsg(t, db, thread, "same-uuid", "payload")
	if first.Seq != 1 {
		t.Fatalf("first seq = %d, want 1", first.Seq)
	}
	// Re-send identical envelope (same client UUID) — even with a different body,
	// dedupe keys on the UUID and returns the original seq.
	again, err := db.Append(context.Background(), wire.Message{
		ThreadID: thread, From: "dev-alice", Kind: wire.KindChat,
		Body: []byte("payload"), ClientUUID: "same-uuid",
	})
	if err != nil {
		t.Fatalf("re-append: %v", err)
	}
	if again.Seq != first.Seq {
		t.Fatalf("dedupe: seq = %d, want unchanged %d", again.Seq, first.Seq)
	}

	// Exactly one row for that client_uuid.
	if n := rawCount(t, path, `SELECT COUNT(*) FROM messages WHERE client_uuid = 'same-uuid'`); n != 1 {
		t.Fatalf("rows for client_uuid = %d, want exactly 1", n)
	}
}

// TestMessages_Since_Pagination proves the authoritative pull: seq>N ascending
// per-thread with a Next cursor, and an empty following page (VAL-PROTO-001).
func TestMessages_Since_Pagination(t *testing.T) {
	db, _ := openTempMessages(t)
	thread := store.ThreadAdmin("dev-alice")
	for i := 1; i <= 5; i++ {
		appendMsg(t, db, thread, fmt.Sprintf("u-%d", i), fmt.Sprintf("body-%d", i))
	}

	page, next, err := db.Since(context.Background(), "dev-alice", 2, 0)
	if err != nil {
		t.Fatalf("Since(2): %v", err)
	}
	gotSeqs := seqsOf(page)
	if want := []int64{3, 4, 5}; !equalSeqs(gotSeqs, want) {
		t.Fatalf("Since(2) seqs = %v, want %v", gotSeqs, want)
	}
	if next != 5 {
		t.Fatalf("Since(2) next = %d, want 5", next)
	}
	// Bodies decrypt back to plaintext (round-trip through at-rest ciphertext).
	if got := string(page[0].Body); got != "body-3" {
		t.Fatalf("decrypted body = %q, want body-3", got)
	}

	// ?since=next → empty page, cursor unchanged.
	empty, next2, err := db.Since(context.Background(), "dev-alice", next, 0)
	if err != nil {
		t.Fatalf("Since(next): %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("Since(next) returned %d messages, want empty", len(empty))
	}
	if next2 != next {
		t.Fatalf("Since(next) next = %d, want unchanged %d", next2, next)
	}
}

// TestMessages_Since_OnlyCallersThreads proves inbox scoping: a dev sees only its
// own threads' messages (VAL-PROTO-001 "caller's threads").
func TestMessages_Since_OnlyCallersThreads(t *testing.T) {
	db, _ := openTempMessages(t)
	appendMsg(t, db, store.ThreadAdmin("dev-alice"), "a1", "for-alice")
	appendMsg(t, db, store.ThreadAdmin("dev-bob"), "b1", "for-bob")
	appendMsg(t, db, store.ThreadPeer("dev-alice", "dev-carol"), "ac1", "alice+carol")

	page, _, err := db.Since(context.Background(), "dev-alice", 0, 0)
	if err != nil {
		t.Fatalf("Since: %v", err)
	}
	if len(page) != 2 { // admin:dev-alice + peer:dev-alice+dev-carol
		t.Fatalf("alice sees %d messages, want 2 (her admin + peer thread)", len(page))
	}
	for _, m := range page {
		if m.ThreadID == store.ThreadAdmin("dev-bob") {
			t.Fatalf("alice leaked bob's admin thread: %+v", m)
		}
	}
}

// TestMessages_AtRestCiphertext inspects the SQLite messages.body column directly
// and asserts it is ciphertext (not the plaintext), while the store still
// decrypts it back on read (VAL-PROTO-004 at-rest clause).
func TestMessages_AtRestCiphertext(t *testing.T) {
	db, path := openTempMessages(t)
	thread := store.ThreadAdmin("dev-alice")
	const secret = "TOP-SECRET-PLAINTEXT-42"
	appendMsg(t, db, thread, "u1", secret)

	// At-rest inspection: open the file independently and read the raw body blob.
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer raw.Close()
	var body []byte
	if err := raw.QueryRow(`SELECT body FROM messages WHERE client_uuid = 'u1'`).Scan(&body); err != nil {
		t.Fatalf("read body: %v", err)
	}
	if len(body) == 0 {
		t.Fatal("body is empty")
	}
	if bytes.Contains(body, []byte(secret)) {
		t.Fatalf("messages.body contains PLAINTEXT at rest: %q", body)
	}
	t.Logf("at-rest body is %d bytes of ciphertext (plaintext %d bytes)", len(body), len(secret))

	// The store still decrypts it back on the pull path.
	page, _, err := db.Since(context.Background(), "dev-alice", 0, 0)
	if err != nil {
		t.Fatalf("Since: %v", err)
	}
	if len(page) != 1 || string(page[0].Body) != secret {
		t.Fatalf("decrypted page = %+v, want single body %q", page, secret)
	}
}

// TestMessages_Retention_CountCap proves the 1000/thread bound evicts the oldest
// rows while seq stays monotonic and never reused (VAL-PROTO-004 retention).
func TestMessages_Retention_CountCap(t *testing.T) {
	db, path := openTempMessages(t)
	thread := store.ThreadAdmin("dev-alice")

	const n = store.MaxPerThread + 1 // 1001
	var last wire.Message
	for i := 1; i <= n; i++ {
		last = appendMsg(t, db, thread, fmt.Sprintf("r-%d", i), fmt.Sprintf("m-%d", i))
	}
	if last.Seq != int64(n) {
		t.Fatalf("last seq = %d, want %d", last.Seq, n)
	}
	// Thread bounded to ≤1000.
	if c := rawCount(t, path, fmt.Sprintf(`SELECT COUNT(*) FROM messages WHERE thread_id='%s'`, thread)); c > store.MaxPerThread {
		t.Fatalf("thread has %d messages, want ≤ %d", c, store.MaxPerThread)
	}
	// The oldest (seq 1) was evicted.
	if c := rawCount(t, path, fmt.Sprintf(`SELECT COUNT(*) FROM messages WHERE thread_id='%s' AND seq=1`, thread)); c != 0 {
		t.Fatalf("seq 1 survived eviction (count=%d)", c)
	}
	// seq is NOT reused: the next append continues at n+1, not at an evicted value.
	nextMsg := appendMsg(t, db, thread, "r-next", "after-evict")
	if nextMsg.Seq != int64(n+1) {
		t.Fatalf("post-eviction seq = %d, want %d (never reused)", nextMsg.Seq, n+1)
	}
}

// TestMessages_Retention_AgeWindow proves the 90d rolling DELETE window evicts
// rows older than the window on the next append (VAL-PROTO-004 retention).
func TestMessages_Retention_AgeWindow(t *testing.T) {
	db, path := openTempMessages(t)
	thread := store.ThreadAdmin("dev-alice")

	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	db.SetNow(func() time.Time { return old })
	appendMsg(t, db, thread, "old-1", "ancient")

	// Jump the clock past the 90d window and append a fresh message → the ancient
	// row falls outside the rolling window and is deleted.
	now := old.Add(store.MaxAge + 24*time.Hour)
	db.SetNow(func() time.Time { return now })
	appendMsg(t, db, thread, "fresh-1", "current")

	if c := rawCount(t, path, `SELECT COUNT(*) FROM messages WHERE client_uuid='old-1'`); c != 0 {
		t.Fatalf(">90d-old row survived (count=%d), want evicted", c)
	}
	if c := rawCount(t, path, `SELECT COUNT(*) FROM messages WHERE client_uuid='fresh-1'`); c != 1 {
		t.Fatalf("fresh row count=%d, want 1", c)
	}
}

// TestMessages_Since_MultiThreadNoLossAcrossPagination is the VAL-MSG-CURSOR-001
// proof: one device enrolled in ≥2 threads, MORE than a page-size of INTERLEAVED
// messages appended so the lighter threads' per-thread seq sit far below the
// heavy thread's, then the whole inbox paged with limit<total via since=Next
// until drained. The returned multiset MUST equal the full appended set — every
// message in every thread exactly once, INCLUDING the lagging threads (zero loss,
// zero duplication). A scalar cursor over per-thread seq (the fixed bug) masks a
// lagging thread forever once a heavier thread's cursor climbs past it; the
// global pull_seq cursor delivers every thread exhaustively.
func TestMessages_Since_MultiThreadNoLossAcrossPagination(t *testing.T) {
	db, _ := openTempMessages(t)
	ctx := context.Background()

	threadA := store.ThreadAdmin("dev-alice")             // heavy thread
	threadB := store.ThreadPeer("dev-alice", "dev-bob")   // lagging thread
	threadC := store.ThreadPeer("dev-alice", "dev-carol") // lagging thread
	// Interleave the three threads in append order, heavily favoring A (3 of every
	// 5), so B and C are scattered THROUGHOUT the global pull order yet their
	// per-thread seq stays far below A's.
	pick := func(i int) string {
		switch i % 5 {
		case 0:
			return threadB
		case 2:
			return threadC
		default:
			return threadA
		}
	}

	const total = 30
	wantBody := make(map[string]string, total) // client_uuid -> plaintext body
	wantThread := make(map[string]string, total)
	perThreadCount := map[string]int{}
	maxSeq := map[string]int64{}
	for i := 0; i < total; i++ {
		thread := pick(i)
		uuid := fmt.Sprintf("u-%d", i)
		body := fmt.Sprintf("payload-%d@%s", i, thread)
		stored, err := db.Append(ctx, wire.Message{
			ThreadID: thread, From: "dev-alice", Kind: wire.KindChat,
			Body: []byte(body), ClientUUID: uuid,
		})
		if err != nil {
			t.Fatalf("append %d (%s): %v", i, thread, err)
		}
		wantBody[uuid] = body
		wantThread[uuid] = thread
		perThreadCount[thread]++
		if stored.Seq > maxSeq[thread] {
			maxSeq[thread] = stored.Seq
		}
	}

	// The lagging precondition is genuinely present: each lighter thread's max
	// per-thread seq is BELOW the heavy thread's — exactly the shape a scalar
	// per-thread-seq cursor masks (heavy A=18, light B=C=6).
	if maxSeq[threadB] >= maxSeq[threadA] || maxSeq[threadC] >= maxSeq[threadA] {
		t.Fatalf("test setup is not lagging: maxSeq A=%d B=%d C=%d", maxSeq[threadA], maxSeq[threadB], maxSeq[threadC])
	}

	// Page the WHOLE inbox with limit < total, continuing with since=Next.
	const limit = 4
	got := map[string]int{} // client_uuid -> times returned
	gotBody := map[string]string{}
	gotThread := map[string]string{}
	since := int64(0)
	pages := 0
	for {
		page, next, err := db.Since(ctx, "dev-alice", since, limit)
		if err != nil {
			t.Fatalf("Since(since=%d): %v", since, err)
		}
		if len(page) > limit {
			t.Fatalf("page returned %d messages, want ≤ limit %d", len(page), limit)
		}
		for _, m := range page {
			got[m.ClientUUID]++
			gotBody[m.ClientUUID] = string(m.Body)
			gotThread[m.ClientUUID] = m.ThreadID
		}
		if len(page) == 0 {
			if next != since {
				t.Fatalf("empty page advanced cursor %d -> %d", since, next)
			}
			break // drained
		}
		if next <= since {
			t.Fatalf("non-empty page did not advance cursor: since=%d next=%d", since, next)
		}
		since = next
		pages++
		if pages > total+5 {
			t.Fatalf("pagination did not terminate after %d pages (cursor stuck at %d)", pages, since)
		}
	}
	if pages < 2 {
		t.Fatalf("only %d page(s) returned — the test must exercise multi-page continuation", pages)
	}

	// Zero loss, zero duplication: exact multiset equality with the appended set.
	if len(got) != total {
		t.Fatalf("distinct messages returned = %d, want %d (loss or over-count)", len(got), total)
	}
	for uuid, body := range wantBody {
		switch got[uuid] {
		case 0:
			t.Errorf("message %s (%q, thread %s) was LOST across pagination", uuid, body, wantThread[uuid])
		case 1:
			if gotBody[uuid] != body {
				t.Errorf("message %s body = %q, want %q (decrypt round-trip)", uuid, gotBody[uuid], body)
			}
			if gotThread[uuid] != wantThread[uuid] {
				t.Errorf("message %s thread = %q, want %q", uuid, gotThread[uuid], wantThread[uuid])
			}
		default:
			t.Errorf("message %s DUPLICATED %d times", uuid, got[uuid])
		}
	}

	// The lagging threads (the specific old-bug victims) are delivered IN FULL.
	perThreadGot := map[string]int{}
	for uuid := range got {
		perThreadGot[gotThread[uuid]]++
	}
	for _, th := range []string{threadA, threadB, threadC} {
		if perThreadGot[th] != perThreadCount[th] {
			t.Errorf("thread %s: delivered %d of %d appended (lagging-thread loss)", th, perThreadGot[th], perThreadCount[th])
		}
	}
}

// TestMessages_Migration_PullSeqBackfillNoLoss proves the pull_seq migration is
// safe for a PRE-EXISTING (old-schema) database: rows written before pull_seq
// existed are backfilled deterministically to unique keys, the post-migration
// multi-thread pull is still exhaustive (zero loss / zero dup), and a fresh
// append continues ABOVE the backfilled high-water without reuse
// (VAL-MSG-CURSOR-001 migration clause).
func TestMessages_Migration_PullSeqBackfillNoLoss(t *testing.T) {
	path := filepath.Join(t.TempDir(), "messages.db")
	ctx := context.Background()

	threadA := store.ThreadAdmin("dev-alice")
	threadB := store.ThreadPeer("dev-alice", "dev-bob") // lagging (4 of 12)

	// 1) Populate with the CURRENT store (real AES-GCM bodies), then simulate an
	//    OLD-schema database by removing the pull_seq column, its unique index, and
	//    the high-water table — the exact shape a pre-pull_seq DB has on disk.
	wantBody := map[string]string{}
	{
		db, err := store.OpenMessageDB(path, msgKey())
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		for i := 0; i < 12; i++ {
			thread := threadA
			if i%3 == 0 {
				thread = threadB
			}
			uuid := fmt.Sprintf("m-%d", i)
			body := fmt.Sprintf("body-%d", i)
			if _, err := db.Append(ctx, wire.Message{
				ThreadID: thread, From: "dev-alice", Kind: wire.KindChat,
				Body: []byte(body), ClientUUID: uuid,
			}); err != nil {
				t.Fatalf("append %d: %v", i, err)
			}
			wantBody[uuid] = body
		}
		db.Close()
	}
	{
		raw, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatalf("raw open: %v", err)
		}
		for _, stmt := range []string{
			`DROP INDEX IF EXISTS ux_messages_pull_seq`,
			`ALTER TABLE messages DROP COLUMN pull_seq`,
			`DROP TABLE IF EXISTS pull_high_water`,
		} {
			if _, err := raw.Exec(stmt); err != nil {
				raw.Close()
				t.Fatalf("downgrade %q: %v", stmt, err)
			}
		}
		// Sanity: the column is really gone (the table has rows, so a surviving
		// column would return a value, not an error).
		var dummy int64
		if err := raw.QueryRow(`SELECT pull_seq FROM messages LIMIT 1`).Scan(&dummy); err == nil {
			raw.Close()
			t.Fatal("downgrade failed: pull_seq column still present")
		}
		raw.Close()
	}

	// 2) Re-open with the current code → migratePullSeq backfills. Multi-thread
	//    pull must be exhaustive with zero loss / zero dup.
	db, err := store.OpenMessageDB(path, msgKey())
	if err != nil {
		t.Fatalf("reopen (migrate): %v", err)
	}
	t.Cleanup(func() { db.Close() })

	got := map[string]int{}
	gotBody := map[string]string{}
	since := int64(0)
	for {
		page, next, err := db.Since(ctx, "dev-alice", since, 3)
		if err != nil {
			t.Fatalf("Since: %v", err)
		}
		for _, m := range page {
			got[m.ClientUUID]++
			gotBody[m.ClientUUID] = string(m.Body)
		}
		if len(page) == 0 {
			break
		}
		since = next
	}
	if len(got) != len(wantBody) {
		t.Fatalf("post-migration distinct messages = %d, want %d", len(got), len(wantBody))
	}
	for uuid, body := range wantBody {
		if got[uuid] != 1 {
			t.Errorf("post-migration message %s returned %d times, want 1", uuid, got[uuid])
		}
		if gotBody[uuid] != body {
			t.Errorf("post-migration body %s = %q, want %q (decrypt round-trip)", uuid, gotBody[uuid], body)
		}
	}

	// 3) A fresh append after migration gets a pull_seq ABOVE every backfilled row
	//    (no reuse) and is delivered exactly once past the drained cursor.
	if _, err := db.Append(ctx, wire.Message{
		ThreadID: threadB, From: "dev-alice", Kind: wire.KindChat,
		Body: []byte("after-migrate"), ClientUUID: "post-migrate",
	}); err != nil {
		t.Fatalf("post-migrate append: %v", err)
	}
	page, _, err := db.Since(ctx, "dev-alice", since, 50)
	if err != nil {
		t.Fatalf("Since after post-migrate append: %v", err)
	}
	if len(page) != 1 || page[0].ClientUUID != "post-migrate" {
		t.Fatalf("post-migrate append not delivered exactly once past cursor %d: %+v", since, page)
	}
}

// ---- helpers ---------------------------------------------------------------

func rawCount(t *testing.T, path, query string) int {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer raw.Close()
	var n int
	if err := raw.QueryRow(query).Scan(&n); err != nil {
		t.Fatalf("count query %q: %v", query, err)
	}
	return n
}

func seqsOf(msgs []wire.Message) []int64 {
	out := make([]int64, len(msgs))
	for i, m := range msgs {
		out[i] = m.Seq
	}
	return out
}

func equalSeqs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
