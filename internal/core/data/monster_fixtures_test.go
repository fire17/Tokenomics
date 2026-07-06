package data

import "testing"

// Monster-fixture regression tests (VAL-FUZZ-013/014) for the Claude JSONL
// reader's skip-malformed contract (claude.go:220 parseClaudeBytesRecords —
// "Malformed lines are skipped; a scan error mid-buffer returns what was
// parsed so one bad line never sinks the whole log"). These pin DETERMINISTIC
// hostile inputs — a record truncated mid-write, and invalid-UTF8 / BOM-prefixed
// lines — that the fuzzers reach probabilistically but which must never regress:
// the parse must skip/degrade the bad line, keep the surrounding good records,
// never error out the whole scan, and never panic.

const (
	// A structurally VALID assistant record (input+output = total 15).
	validClaude15 = `{"type":"assistant","requestId":"good1","message":{"model":"m","usage":{"input_tokens":10,"output_tokens":5}}}`
	// A record cut off mid-write: the JSON object is never closed (a real symptom
	// of a log flushed while the process was killed).
	truncatedClaude = `{"type":"assistant","requestId":"cut","message":{"model":"m","usage":{"input_tokens":7,"output`
)

// TestParseClaude_TruncatedMidRecord: a JSONL stream truncated mid-record must
// yield the records that DID parse and silently drop the incomplete tail — never
// error the whole scan, never panic.
func TestParseClaude_TruncatedMidRecord(t *testing.T) {
	// (a) A valid record followed by a truncated tail (no trailing newline).
	recs := ParseClaudeBytes([]byte(validClaude15 + "\n" + truncatedClaude))
	if len(recs) != 1 {
		t.Fatalf("valid + truncated tail: got %d records, want 1 (tail skipped)", len(recs))
	}
	if recs[0].TotalTokens != 15 {
		t.Fatalf("surviving record total = %d, want 15", recs[0].TotalTokens)
	}

	// (b) The truncated record BEFORE a valid one: the bad first line must not
	// sink the good record after it.
	recs = ParseClaudeBytes([]byte(truncatedClaude + "\n" + validClaude15))
	if len(recs) != 1 || recs[0].TotalTokens != 15 {
		t.Fatalf("truncated-then-valid: got %d records (want 1, total 15) — a leading bad line sank the scan", len(recs))
	}

	// (c) A stream that is ONLY a truncated record degrades to zero records — no
	// panic, no fabricated total.
	if recs := ParseClaudeBytes([]byte(truncatedClaude)); len(recs) != 0 {
		t.Fatalf("truncated-only: got %d records, want 0", len(recs))
	}
}

// TestParseClaude_InvalidUTF8AndBOM: a UTF-8 BOM prefix and an invalid-UTF8 line
// are treated as malformed and skipped, while clean records around them survive.
// Documents the actual degrade: a BOM at the start of a line makes that line
// invalid JSON (U+FEFF is not JSON whitespace and is not stripped), so a
// BOM-prefixed record is dropped — but it never sinks neighbouring clean records
// and never panics.
func TestParseClaude_InvalidUTF8AndBOM(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	clean1 := `{"type":"assistant","requestId":"clean1","message":{"usage":{"input_tokens":3,"output_tokens":2}}}` // total 5
	clean2 := `{"type":"assistant","requestId":"clean2","message":{"usage":{"input_tokens":4}}}`                   // total 4
	badUTF8 := "\xff\xfe not-valid-utf8 \x00 \xc3\x28 garbage"                                                     // invalid byte sequences

	// line1: BOM + otherwise-valid record (skipped as malformed)
	// line2: clean record (parsed)
	// line3: invalid-UTF8 garbage (skipped)
	// line4: clean record (parsed)
	bomRecord := `{"type":"assistant","requestId":"bommed","message":{"usage":{"input_tokens":99}}}`
	in := []byte(bom + bomRecord + "\n" + clean1 + "\n" + badUTF8 + "\n" + clean2)

	recs := ParseClaudeBytes(in)
	if len(recs) != 2 {
		t.Fatalf("BOM + invalid-UTF8 among clean records: got %d records, want 2 (both clean records survive)", len(recs))
	}
	var sum int64
	for _, r := range recs {
		sum += r.TotalTokens
	}
	if sum != 9 { // clean1(5) + clean2(4); the BOM-prefixed record's 99 must NOT appear
		t.Fatalf("surviving token sum = %d, want 9 (BOM-prefixed record dropped, not counted)", sum)
	}
}
