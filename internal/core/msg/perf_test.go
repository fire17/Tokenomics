package msg

import (
	"fmt"
	"os"
	"sort"
	"testing"
	"time"
)

// p95 returns the 95th-percentile sample.
func p95(samples []time.Duration) time.Duration {
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	return samples[(len(samples)*95)/100]
}

// seedThreadAtCap fills one thread to the per-thread cap via a single ingest
// batch, so the perf paths run against a store at cap (VAL-MSG-017/018).
func seedThreadAtCap(t testing.TB, s *Store, thread string) {
	t.Helper()
	now := time.Now().UTC()
	batch := make([]Message, 0, s.perThreadCap)
	for i := 1; i <= s.perThreadCap; i++ {
		batch = append(batch, inboundMsg(thread, int64(i), now))
	}
	if applied, err := s.Ingest(batch); err != nil || applied != s.perThreadCap {
		t.Fatalf("seed: applied=%d err=%v", applied, err)
	}
}

// TestPerf_AppendP95UnderBudget pins VAL-MSG-017: an NDJSON append over a
// store at cap (1000 messages in-thread) is O(1) — a single line append, log
// bytes strictly extended, no full-log rewrite — with p95 < 1 ms
// (DESIGN §13). NOTE: a loaded CI box can flake this; rerun before believing
// a failure (project memory: perf tests under parallel agent load).
func TestPerf_AppendP95UnderBudget(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("perf budgets are asserted without -race instrumentation (correctness still race-gated)")
	}
	if os.Getenv("GITHUB_ACTIONS") != "" {
		t.Skip("wall-clock perf budget flakes on shared CI runners (live run 28893621092); enforced locally + pre-push")
	}
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	thread := AdminThread("dev1")
	seedThreadAtCap(t, s, thread)
	sizeBefore := s.logBytes
	compactionsBefore := s.Health().CompactionTotal

	const samples = 2000
	durations := make([]time.Duration, 0, samples)
	for i := 0; i < samples; i++ {
		m := validChat()
		m.ThreadID = thread
		m.ClientUUID = fmt.Sprintf("uuid-perf-%d", i)
		start := time.Now()
		if _, err := s.Append(&m); err != nil {
			t.Fatal(err)
		}
		durations = append(durations, time.Since(start))
	}

	got := p95(durations)
	if got >= time.Millisecond {
		t.Errorf("append p95 = %v, budget < 1ms (DESIGN §13; rerun under load before believing)", got)
	}
	if s.logBytes <= sizeBefore {
		t.Error("log did not grow by appends")
	}
	if s.Health().CompactionTotal != compactionsBefore {
		t.Error("appends triggered a full-log rewrite (compaction) on the hot path")
	}
	t.Logf("append p95 = %v over %d samples at cap (budget 1ms)", got, samples)
}

// TestPerf_IndexRewriteP95UnderBudget pins VAL-MSG-018: the atomic index
// rewrite on mark-read/cursor advance stays under 5 ms p95 with the index at
// cap — a full 4096-UUID dedupe ring plus a large thread map (DESIGN §13).
func TestPerf_IndexRewriteP95UnderBudget(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("perf budgets are asserted without -race instrumentation (correctness still race-gated)")
	}
	if os.Getenv("GITHUB_ACTIONS") != "" {
		t.Skip("wall-clock perf budget flakes on shared CI runners (live run 28893621092); enforced locally + pre-push")
	}
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	// The marked thread holds a full cap of records (worst-case recompute) —
	// seeded FIRST so the synthetic metas below cannot dedupe its seqs away.
	thread := AdminThread("dev000")
	seedThreadAtCap(t, s, thread)
	// Max the index: 500 further thread metas + the full dedupe ring.
	now := time.Now().UTC()
	for i := 1; i <= 500; i++ {
		id := AdminThread(fmt.Sprintf("dev%03d", i))
		s.idx.Threads[id] = ThreadMeta{ID: id, Kind: ThreadKindAdmin, ReadUpTo: 3, LastSeq: 9, Unread: 6, UpdatedAt: now}
	}
	for i := 0; i < seenRingCap; i++ {
		s.addSeenUUIDLocked(fmt.Sprintf("ring-uuid-%04d-aaaaaaaaaaaaaaaaaaaaaaaa", i))
	}

	const samples = 300
	durations := make([]time.Duration, 0, samples)
	for i := 1; i <= samples; i++ {
		start := time.Now()
		if err := s.MarkRead(thread, int64(i)); err != nil {
			t.Fatal(err)
		}
		durations = append(durations, time.Since(start))
	}

	got := p95(durations)
	if got >= 5*time.Millisecond {
		t.Errorf("index rewrite p95 = %v, budget < 5ms (DESIGN §13; rerun under load before believing)", got)
	}
	t.Logf("index rewrite p95 = %v over %d mark-reads at cap (budget 5ms)", got, samples)
}

// BenchmarkAppend is the evidence companion of TestPerf_AppendP95UnderBudget.
func BenchmarkAppend(b *testing.B) {
	base := b.TempDir()
	b.Setenv("XDG_CONFIG_HOME", base)
	s, err := OpenStore(StoreName)
	if err != nil {
		b.Fatal(err)
	}
	thread := AdminThread("dev1")
	seedThreadAtCap(b, s, thread)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m := validChat()
		m.ThreadID = thread
		m.ClientUUID = fmt.Sprintf("uuid-bench-%d", i)
		if _, err := s.Append(&m); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkMarkReadIndexRewrite is the evidence companion of
// TestPerf_IndexRewriteP95UnderBudget.
func BenchmarkMarkReadIndexRewrite(b *testing.B) {
	base := b.TempDir()
	b.Setenv("XDG_CONFIG_HOME", base)
	s, err := OpenStore(StoreName)
	if err != nil {
		b.Fatal(err)
	}
	thread := AdminThread("dev000")
	seedThreadAtCap(b, s, thread)
	now := time.Now().UTC()
	for i := 1; i <= 500; i++ {
		id := AdminThread(fmt.Sprintf("dev%03d", i))
		s.idx.Threads[id] = ThreadMeta{ID: id, Kind: ThreadKindAdmin, ReadUpTo: 3, LastSeq: 9, Unread: 6, UpdatedAt: now}
	}
	for i := 0; i < seenRingCap; i++ {
		s.addSeenUUIDLocked(fmt.Sprintf("ring-uuid-%04d-aaaaaaaaaaaaaaaaaaaaaaaa", i))
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := s.MarkRead(thread, int64(i+1)); err != nil {
			b.Fatal(err)
		}
	}
}
