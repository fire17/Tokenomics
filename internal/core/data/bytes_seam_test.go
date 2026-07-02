package data

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// VAL-CORE-004: ParseCodexBytes drives the same parse path the file reader uses,
// so parsing a fixture's raw bytes yields exactly the record the file reader
// produces from the same bytes.
func TestParseCodexBytesSeam(t *testing.T) {
	path := filepath.Join(codexFixtureRoot(), "sessions", "2026", "01", "01", "rollout-good1.jsonl")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	recBytes, okBytes, err := ParseCodexBytes(b)
	if err != nil {
		t.Fatalf("ParseCodexBytes: %v", err)
	}
	recFile, okFile, err := parseCodexSession(path)
	if err != nil {
		t.Fatalf("parseCodexSession: %v", err)
	}
	if okBytes != okFile {
		t.Fatalf("ok mismatch: bytes=%v file=%v", okBytes, okFile)
	}
	if !okBytes {
		t.Fatal("fixture should yield a usable record")
	}
	if !reflect.DeepEqual(recBytes, recFile) {
		t.Fatalf("byte-seam record != file-reader record:\n bytes=%+v\n file =%+v", recBytes, recFile)
	}
}

// VAL-CORE-004: the byte seam drives the real >16 MB-line-bounded path — an
// oversized junk line is skipped, and a token_count AFTER it is still captured
// (the exact regression the ReadLine drain path fixes: never drop the session's
// LAST cumulative total behind an oversized line).
func TestParseCodexBytes_OversizedLineDoesNotDropLater(t *testing.T) {
	var sb bytes.Buffer
	sb.WriteString(`{"type":"turn_context","payload":{"model":"gpt-x","effort":"high"}}` + "\n")
	// A single >16 MiB junk line: must be skipped, never fatal.
	sb.WriteByte('{')
	sb.Write(bytes.Repeat([]byte("A"), 17*1024*1024))
	sb.WriteString("}\n")
	// A real cumulative token_count AFTER the junk line — must still be captured.
	sb.WriteString(`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":4242}}}}` + "\n")

	rec, ok, err := ParseCodexBytes(sb.Bytes())
	if err != nil {
		t.Fatalf("ParseCodexBytes: %v", err)
	}
	if !ok || rec.TotalTokens != 4242 {
		t.Fatalf("oversized line dropped the later token_count: ok=%v rec=%+v", ok, rec)
	}
}

// Arbitrary/garbage bytes never panic and yield no record (fuzz-safety floor for
// the seam quality's FuzzParseCodex drives).
func TestParseCodexBytes_GarbageNeverPanics(t *testing.T) {
	for _, in := range []string{"", "\n\n\n", "not json", "{", "]]]{{{", "\x00\x01\x02"} {
		if _, ok, err := ParseCodexBytes([]byte(in)); err != nil || ok {
			t.Fatalf("garbage %q: want (ok=false,err=nil), got ok=%v err=%v", in, ok, err)
		}
	}
}

// VAL-CORE-004 (Claude equivalent): ParseClaudeBytes drives the same parse path
// the file reader uses, so parsing a fixture's raw bytes yields exactly the
// records the file reader produces from the same bytes.
func TestParseClaudeBytesSeam(t *testing.T) {
	path := filepath.Join(claudeFixtureRoot(), "demo", "session.jsonl")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	got := ParseClaudeBytes(b)
	want := parseClaudeFileRecords(path)
	if len(got) != len(want) {
		t.Fatalf("record count mismatch: byte-seam=%d file-reader=%d", len(got), len(want))
	}
	if len(got) == 0 {
		t.Fatal("fixture should yield assistant records")
	}
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i].Rec) {
			t.Fatalf("record %d: byte-seam != file-reader:\n bytes=%+v\n file =%+v", i, got[i], want[i].Rec)
		}
	}
}

// Claude byte seam: only type=="assistant" records contribute, and garbage lines
// are skipped without panicking.
func TestParseClaudeBytes_FiltersAndNeverPanics(t *testing.T) {
	in := strings.Join([]string{
		`{"type":"user","message":{"model":"m","usage":{"input_tokens":9}}}`, // not assistant → ignored
		`garbage not json`,
		`{"type":"assistant","requestId":"r1","message":{"model":"claude","usage":{"input_tokens":5,"output_tokens":2}}}`,
		``,
	}, "\n")
	got := ParseClaudeBytes([]byte(in))
	if len(got) != 1 {
		t.Fatalf("want 1 assistant record, got %d: %+v", len(got), got)
	}
	if got[0].InputTokens != 5 || got[0].OutputTokens != 2 {
		t.Fatalf("record tokens wrong: %+v", got[0])
	}
}
