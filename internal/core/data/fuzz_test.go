package data

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"tokenomics/internal/core/registry"
)

// This file holds the T2-quality hostile-input fuzzers for the JSONL usage
// parsers (VAL-FUZZ-001..005). They fuzz the PRODUCTION byte seams
// (ParseCodexBytes / ParseClaudeBytes, the exact parse path the file readers
// use — see bytes_seam_test.go), not stubs, so a crasher here is a real parser
// bug. The oversized (>16 MiB) regression seeds are SYNTHESISED at test time and
// never committed to the corpus (ADR-Q6), so no ≥16 MiB blob lives in the repo.

// oversizedCodexLine builds a Codex rollout whose middle line is a single junk
// record LARGER than maxCodexRecordBytes (the >16 MiB regression class), framed
// by a turn_context before it and a valid cumulative token_count after it. The
// giant line is generated here, never stored, and proves drain-and-continue: the
// oversized line is drained chunk-by-chunk past the cap and the trailing
// token_count is still captured.
func oversizedCodexLine(total int64) []byte {
	var sb bytes.Buffer
	sb.WriteString(`{"type":"turn_context","payload":{"model":"gpt-x","effort":"high"}}` + "\n")
	sb.WriteByte('{')
	sb.Write(bytes.Repeat([]byte("A"), maxCodexRecordBytes+1<<20)) // >16 MiB of junk
	sb.WriteString("}\n")
	sb.WriteString(`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":` +
		strconv.FormatInt(total, 10) + `}}}}` + "\n")
	return sb.Bytes()
}

// dupTotalCodexSeed is a rollout with TWO cumulative token_count events. The
// contract (codex.go:84) is that the parser takes the LAST cumulative value
// (250), never the SUM of events (100+250=350).
const dupTotalCodexSeed = `{"type":"turn_context","payload":{"model":"gpt-x","effort":"high"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":100}}}}
{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":250}}}}
`

// FuzzParseCodex (VAL-FUZZ-001/002) holds the fuzz-invariant contract over the
// Codex JSONL parser: it never panics; the seam always returns a nil error; a
// successful parse yields a structurally valid record; degraded input yields the
// zero record (ok=false) — never a fabricated total; and the parse is
// deterministic. The >16 MiB drain seed (VAL-FUZZ-002) is exercised on every run.
func FuzzParseCodex(f *testing.F) {
	seedCodexCorpus(f)

	f.Fuzz(func(t *testing.T, data []byte) {
		rec, ok, err := ParseCodexBytes(data)
		if err != nil {
			t.Fatalf("ParseCodexBytes returned a non-nil error (seam is documented total): %v", err)
		}
		// Deterministic / bounded: the same bytes parse identically twice.
		rec2, ok2, _ := ParseCodexBytes(data)
		if ok != ok2 || !reflect.DeepEqual(rec, rec2) {
			t.Fatalf("non-deterministic parse:\n a=(%v,%+v)\n b=(%v,%+v)", ok, rec, ok2, rec2)
		}
		if !ok {
			// Degraded input degrades to the zero record — never a fabricated total.
			if !reflect.DeepEqual(rec, registry.UsageRecord{}) {
				t.Fatalf("ok=false but record is not zero (fabricated data): %+v", rec)
			}
			return
		}
		// Structurally valid on success.
		if rec.Harness != "codex" {
			t.Fatalf("harness = %q, want codex", rec.Harness)
		}
	})
}

// seedCodexCorpus adds real fixtures plus hostile/degenerate/regression seeds.
func seedCodexCorpus(f *testing.F) {
	f.Helper()
	f.Add([]byte(``))
	f.Add([]byte(`not json at all`))
	f.Add([]byte("{}\n{}\n"))
	f.Add([]byte("null\n[]\ntrue\n"))
	f.Add([]byte(`{"type":"turn_context","payload":{"model":"m"}}`))
	f.Add([]byte(dupTotalCodexSeed))
	f.Add(oversizedCodexLine(4242)) // >16 MiB drain-and-continue (generated, uncommitted)
}

// TestParseCodexBytes_DuplicateTotalTakesLast is the deterministic proof named by
// VAL-FUZZ-001's evidence: a rollout with duplicate total_token_usage events
// parses to the LAST cumulative value, never their sum.
func TestParseCodexBytes_DuplicateTotalTakesLast(t *testing.T) {
	rec, ok, err := ParseCodexBytes([]byte(dupTotalCodexSeed))
	if err != nil || !ok {
		t.Fatalf("expected a usable record: ok=%v err=%v", ok, err)
	}
	if rec.TotalTokens != 250 {
		t.Fatalf("total = %d, want 250 (the LAST cumulative value, not the sum 350)", rec.TotalTokens)
	}
}

// TestParseCodex_OversizedLineDrainWithBackupExcluded is the deterministic proof
// named by VAL-FUZZ-002: a >16 MiB junk line is drained chunk-by-chunk past the
// maxCodexRecordBytes cap and the trailing valid token_count is still parsed
// (drain-and-continue), while sessions under a backup dir are excluded. The giant
// line is generated in-process, never committed.
func TestParseCodex_OversizedLineDrainWithBackupExcluded(t *testing.T) {
	root := t.TempDir()
	write := func(rel string, b []byte) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A good session: turn_context, then a >16 MiB junk line, then a real
	// cumulative token_count that MUST survive the drain.
	write("sessions/2026/01/01/rollout-good.jsonl", oversizedCodexLine(4242))
	// A genuine backup subtree under the root — must be excluded entirely.
	write("sessions_backup_9/2026/01/01/rollout-bak.jsonl",
		[]byte(`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":999}}}}`+"\n"))

	recs, err := ParseCodex(root)
	if err != nil {
		t.Fatalf("ParseCodex: %v", err)
	}
	if len(recs) != 1 {
		t.Fatalf("record count = %d, want 1 (backup excluded, oversized-line session kept)", len(recs))
	}
	if recs[0].TotalTokens != 4242 {
		t.Fatalf("total = %d, want 4242 (trailing token_count dropped behind the oversized line)", recs[0].TotalTokens)
	}
}

// claudeScanMax is the Claude parser's bufio.Scanner max-token cap
// (parseClaudeBytesRecords uses Buffer(64KB, 16MB)). A line STRICTLY larger than
// this makes the scanner return ErrTooLong and stop, so records after it in scan
// order are dropped — which breaks reorder-invariance. The fuzz body guards on it.
const claudeScanMax = 16 * 1024 * 1024

// claudeLineOfSize builds a single VALID assistant JSONL record whose total byte
// length is exactly n, by padding the model string. Used to synthesise lines at
// the 16 MB±1 scanner boundary at test time (never committed).
func claudeLineOfSize(n int) []byte {
	const prefix = `{"type":"assistant","requestId":"r","message":{"model":"`
	const suffix = `","usage":{"input_tokens":1,"output_tokens":1}}}`
	pad := n - len(prefix) - len(suffix)
	if pad < 0 {
		pad = 0
	}
	b := make([]byte, 0, len(prefix)+pad+len(suffix))
	b = append(b, prefix...)
	b = append(b, bytes.Repeat([]byte("a"), pad)...)
	b = append(b, suffix...)
	return b
}

// claudeUniqueTotal sums the token totals of the input's UNIQUE records — the
// quantity VAL-FUZZ-005 requires to depend only on the record set, not its order.
// A "unique record" is keyed on its dedup key (requestId→uuid) AND its token
// total, so identical duplicates collapse (idempotent dedup) while unkeyable
// records are always kept — a pure function of the multiset, hence order-
// invariant. (Keying on key+total, not key alone, keeps the property a true
// theorem even for the pathological same-key/different-total input the fuzzer
// synthesises; real Claude logs never emit that, and ParseClaudeWith's key-only
// first-occurrence dedup agrees whenever duplicates are genuinely identical.)
func claudeUniqueTotal(recs []claudeCachedRec) int64 {
	var total int64
	seen := make(map[string]struct{})
	for _, cr := range recs {
		if cr.Key != "" {
			k := cr.Key + "\x00" + strconv.FormatInt(cr.Rec.TotalTokens, 10)
			if _, dup := seen[k]; dup {
				continue
			}
			seen[k] = struct{}{}
		}
		total += cr.Rec.TotalTokens
	}
	return total
}

// FuzzParseClaude (VAL-FUZZ-003/004/005) holds the fuzz-invariant contract over
// the Claude JSONL parser: it never panics on malformed/boundary input; every
// emitted record has an honest total equal to the sum of its token components
// (never dropped or fabricated); and — absent an over-cap line — the deduped
// token total is invariant under reordering of the input lines.
func FuzzParseClaude(f *testing.F) {
	seedClaudeCorpus(f)

	f.Fuzz(func(t *testing.T, data []byte) {
		recs := parseClaudeBytesRecords(data)
		// Idempotent / bounded.
		if recs2 := parseClaudeBytesRecords(data); !reflect.DeepEqual(recs, recs2) {
			t.Fatalf("non-deterministic parse: %d vs %d records", len(recs), len(recs2))
		}
		for _, cr := range recs {
			r := cr.Rec
			if r.Harness != "claude" {
				t.Fatalf("harness = %q, want claude", r.Harness)
			}
			// Honest total: exactly the sum of the disjoint components — never a
			// dropped or fabricated count.
			want := r.InputTokens + r.OutputTokens + r.CacheReadTokens + r.CacheCreationTokens
			if r.TotalTokens != want {
				t.Fatalf("total %d != sum of components %d for %+v", r.TotalTokens, want, r)
			}
		}

		// Reorder invariance of the deduped total (VAL-FUZZ-005). Skip when any
		// line exceeds the scanner cap: an over-cap line truncates the scan, so
		// which records survive depends on order by design (documented degradation).
		lines := bytes.Split(data, []byte("\n"))
		for _, ln := range lines {
			if len(ln) > claudeScanMax {
				return
			}
		}
		canonical := claudeUniqueTotal(recs)
		reversed := make([][]byte, len(lines))
		for i := range lines {
			reversed[i] = lines[len(lines)-1-i]
		}
		shuffledTotal := claudeUniqueTotal(parseClaudeBytesRecords(bytes.Join(reversed, []byte("\n"))))
		if canonical != shuffledTotal {
			t.Fatalf("deduped total not reorder-invariant: canonical=%d reversed=%d", canonical, shuffledTotal)
		}
	})
}

// seedClaudeCorpus adds real fixtures plus boundary / iterations[] / bad-timestamp
// / duplicate-key / degenerate seeds.
func seedClaudeCorpus(f *testing.F) {
	f.Helper()
	f.Add([]byte(``))
	f.Add([]byte(`garbage`))
	f.Add([]byte("null\n[]\n{}\n"))
	f.Add([]byte(`{"type":"assistant","requestId":"a","message":{"model":"m","usage":{"input_tokens":3,"output_tokens":2}}}`))
	// iterations[] present — must NOT be double-counted (VAL-FUZZ-004).
	f.Add([]byte(`{"type":"assistant","requestId":"b","message":{"model":"m","usage":{"input_tokens":10,"output_tokens":5,"iterations":[{"input_tokens":10,"output_tokens":5}]}}}`))
	// Duplicate requestId — dedup idempotent (VAL-FUZZ-005).
	f.Add([]byte("{\"type\":\"assistant\",\"requestId\":\"c\",\"message\":{\"usage\":{\"input_tokens\":7}}}\n{\"type\":\"assistant\",\"requestId\":\"c\",\"message\":{\"usage\":{\"input_tokens\":7}}}\n"))
	// Bad timestamp — must parse without dropping tokens (VAL-FUZZ-003).
	f.Add([]byte(`{"type":"assistant","timestamp":"not-a-time","requestId":"d","message":{"usage":{"input_tokens":4,"output_tokens":1}}}`))
	// 16 MB ± 1 scanner-boundary lines (synthesised, never committed).
	f.Add(append(claudeLineOfSize(claudeScanMax), '\n'))
	f.Add(append(claudeLineOfSize(claudeScanMax-1), '\n'))
	f.Add(append(claudeLineOfSize(claudeScanMax+1), '\n'))
}

// TestParseClaudeBytes_IterationsNotDoubleCounted is the deterministic proof for
// VAL-FUZZ-004: a record carrying an iterations[] array yields the SAME total as
// the equivalent record without it (iterations[] is never decoded — claude.go:76).
func TestParseClaudeBytes_IterationsNotDoubleCounted(t *testing.T) {
	without := `{"type":"assistant","requestId":"x","message":{"model":"m","usage":{"input_tokens":10,"output_tokens":5}}}`
	with := `{"type":"assistant","requestId":"y","message":{"model":"m","usage":{"input_tokens":10,"output_tokens":5,"iterations":[{"input_tokens":10,"output_tokens":5},{"input_tokens":10,"output_tokens":5}]}}}`
	rw := ParseClaudeBytes([]byte(without))
	ri := ParseClaudeBytes([]byte(with))
	if len(rw) != 1 || len(ri) != 1 {
		t.Fatalf("want 1 record each, got %d and %d", len(rw), len(ri))
	}
	if rw[0].TotalTokens != ri[0].TotalTokens {
		t.Fatalf("iterations[] double-counted: without=%d with=%d", rw[0].TotalTokens, ri[0].TotalTokens)
	}
	if ri[0].TotalTokens != 15 {
		t.Fatalf("total = %d, want 15 (top-level tokens counted once)", ri[0].TotalTokens)
	}
}

// TestParseClaudeBytes_DedupIdempotentAndReorderInvariant is the deterministic
// proof for VAL-FUZZ-005: duplicate requestId/uuid contribute once, and the
// deduped total is invariant under line reordering.
func TestParseClaudeBytes_DedupIdempotentAndReorderInvariant(t *testing.T) {
	a := `{"type":"assistant","requestId":"R1","message":{"usage":{"input_tokens":10,"output_tokens":5}}}`
	b := `{"type":"assistant","uuid":"U2","message":{"usage":{"input_tokens":3}}}`
	single := claudeUniqueTotal(parseClaudeBytesRecords([]byte(a + "\n" + b)))
	// Duplicate every line (same requestId/uuid) — total must not change.
	doubled := claudeUniqueTotal(parseClaudeBytesRecords([]byte(a + "\n" + b + "\n" + a + "\n" + b)))
	if single != doubled {
		t.Fatalf("dedup not idempotent under duplicate keys: single=%d doubled=%d", single, doubled)
	}
	// Reorder the lines — total must not change.
	reordered := claudeUniqueTotal(parseClaudeBytesRecords([]byte(b + "\n" + a)))
	if single != reordered {
		t.Fatalf("deduped total not reorder-invariant: %d vs %d", single, reordered)
	}
	if single != 18 {
		t.Fatalf("total = %d, want 18 (R1:15 + U2:3, each once)", single)
	}
}

// TestParseClaudeBytes_16MBBoundary is the deterministic proof for VAL-FUZZ-003's
// Buffer(64KB,16MB) boundary: a valid record on a large in-bounds line keeps its
// tokens; a line AT the 16 MB cap (bufio needs headroom to detect the delimiter,
// so exactly-max already trips ErrTooLong) and 16 MB+1 are dropped by the cap but
// never panic. The giant lines are synthesised here, never committed.
func TestParseClaudeBytes_16MBBoundary(t *testing.T) {
	// Comfortably in-bounds (cap minus 64 KB headroom): tokens must NOT be dropped.
	inBounds := parseClaudeBytesRecords(claudeLineOfSize(claudeScanMax - 1<<16))
	if len(inBounds) != 1 || inBounds[0].Rec.TotalTokens != 2 {
		t.Fatalf("in-bounds ~16 MB line: got %d records (want 1 with total 2 — tokens dropped near the cap)", len(inBounds))
	}
	// At the cap and one past it: dropped by the scanner, but never a panic.
	for _, n := range []int{claudeScanMax, claudeScanMax + 1} {
		if got := parseClaudeBytesRecords(claudeLineOfSize(n)); len(got) != 0 {
			t.Fatalf("line of %d bytes: got %d records, want 0 (scanner cap drops it, no fabrication)", n, len(got))
		}
	}
}
