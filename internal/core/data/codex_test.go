package data

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// codexFixtureRoot is the injected fixture root standing in for ~/.codex/sessions
// during deterministic tests. It intentionally contains sibling backup dirs.
func codexFixtureRoot() string { return filepath.Join("testdata", "codex") }

// VAL-DATA-CODEX-001: per session the parser uses the LAST cumulative
// token_count (never the sum of events), and stale backup dirs are excluded.
func TestParseCodex_LastNotSum_BackupExcluded(t *testing.T) {
	recs, err := ParseCodex(codexFixtureRoot())
	if err != nil {
		t.Fatalf("ParseCodex: %v", err)
	}
	// Two good sessions under sessions/; four rollouts under backup dirs
	// (sessions_backup_*, "sessions copy update", sessions_update, .codex_backup_*)
	// must all be excluded.
	if len(recs) != 2 {
		t.Fatalf("record count = %d, want 2 (backup rollouts excluded)", len(recs))
	}

	var got1 bool
	for _, r := range recs {
		if r.Model == "gpt-backup" {
			t.Fatalf("a backup-dir rollout leaked into totals: %+v", r)
		}
		if r.Model == "gpt-5.3-codex" {
			got1 = true
			// good1 has two non-empty token_count events (cumulative 120 then 360)
			// plus a trailing empty event. Last-not-sum ⇒ 360, not 120+360=480.
			if r.TotalTokens != 360 {
				t.Errorf("good1 total = %d, want 360 (LAST cumulative, not the sum)", r.TotalTokens)
			}
			if r.InputTokens != 300 || r.OutputTokens != 60 {
				t.Errorf("good1 in/out = %d/%d, want 300/60", r.InputTokens, r.OutputTokens)
			}
			if r.CacheReadTokens != 40 { // cached_input_tokens
				t.Errorf("good1 cached_input = %d, want 40", r.CacheReadTokens)
			}
			if r.ReasoningTokens != 15 {
				t.Errorf("good1 reasoning = %d, want 15", r.ReasoningTokens)
			}
		}
	}
	if !got1 {
		t.Error("good1 (gpt-5.3-codex) session missing from records")
	}
}

// VAL-DATA-CODEX-002: input/cached/output/reasoning/total plus model and effort
// are attributed to the right per-model and per-effort buckets.
func TestParseCodex_Categorization(t *testing.T) {
	recs, err := ParseCodex(codexFixtureRoot())
	if err != nil {
		t.Fatalf("ParseCodex: %v", err)
	}
	agg := Summarize(recs)

	if _, ok := agg.ByModel["gpt-5.3-codex"]; !ok {
		t.Error("model gpt-5.3-codex missing")
	}
	if _, ok := agg.ByModel["gpt-5.4"]; !ok {
		t.Error("model gpt-5.4 missing")
	}

	high := agg.ByEffort["high"]
	if high.TotalTokens != 360 { // good1 only
		t.Errorf("effort=high total = %d, want 360", high.TotalTokens)
	}
	med := agg.ByEffort["medium"]
	if med.TotalTokens != 60 { // good2 only
		t.Errorf("effort=medium total = %d, want 60", med.TotalTokens)
	}

	g2 := agg.ByModel["gpt-5.4"]
	if g2.InputTokens != 50 || g2.OutputTokens != 10 || g2.CacheReadTokens != 5 || g2.ReasoningTokens != 2 || g2.TotalTokens != 60 {
		t.Errorf("gpt-5.4 bucket = %+v, want in50/out10/cached5/reason2/total60", g2)
	}
}

// isCodexBackupPath must reject each stale-backup segment form.
func TestIsCodexBackupPath(t *testing.T) {
	cases := map[string]bool{
		"/x/.codex/sessions/2026/01/01/rollout-a.jsonl":                 false,
		"/x/.codex/sessions_backup_021326/2026/01/rollout-a.jsonl":      true,
		"/x/.codex/sessions copy update/2026/01/rollout-a.jsonl":        true,
		"/x/.codex/sessions_update/2026/01/rollout-a.jsonl":             true,
		"/x/.codex_backup_20260101/sessions/2026/01/rollout-a.jsonl":    true,
		"/x/.codex/archived_sessions/2026/rollout-a.jsonl":              false,
	}
	for path, want := range cases {
		if got := isCodexBackupPath(path); got != want {
			t.Errorf("isCodexBackupPath(%q) = %v, want %v", path, got, want)
		}
	}
}

// Regression (bug #1, VAL-DATA-CODEX-001): a single oversized (>16MB) junk line
// must NOT stop parsing — later token_count events after it are still read, so
// the parser returns the LAST cumulative total, not an earlier one. A
// length-capped bufio.Scanner would hit ErrTooLong and silently drop the tail.
func TestParseCodexSession_OversizedLineDoesNotDropLaterTokens(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout-oversized.jsonl")
	oversized := strings.Repeat("x", 17*1024*1024) // > the old 16MB Scanner cap
	content := strings.Join([]string{
		`{"type":"turn_context","payload":{"model":"gpt-x","effort":"high"}}`,
		`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":80,"output_tokens":20,"total_tokens":100}}}}`,
		oversized, // junk line larger than any real record — must be skipped, not fatal
		`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":400,"output_tokens":100,"total_tokens":500}}}}`,
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	rec, ok, err := parseCodexSession(path)
	if err != nil || !ok {
		t.Fatalf("parseCodexSession ok=%v err=%v, want a record", ok, err)
	}
	if rec.TotalTokens != 500 {
		t.Errorf("TotalTokens = %d, want 500 (LAST token_count after the oversized line)", rec.TotalTokens)
	}
	if rec.Model != "gpt-x" {
		t.Errorf("Model = %q, want gpt-x", rec.Model)
	}
}

// Regression (bug #2, VAL-DATA-CODEX-002): effort is sticky like model — a later
// turn_context that OMITS effort keeps the previously-set value rather than
// resetting it to "".
func TestParseCodexSession_EffortIsSticky(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout-effort.jsonl")
	content := strings.Join([]string{
		`{"type":"turn_context","payload":{"model":"gpt-a","effort":"high"}}`,
		`{"type":"turn_context","payload":{"model":"gpt-a"}}`, // 2nd turn omits effort
		`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":100}}}}`,
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	rec, ok, err := parseCodexSession(path)
	if err != nil || !ok {
		t.Fatalf("parseCodexSession ok=%v err=%v, want a record", ok, err)
	}
	if rec.Effort != "high" {
		t.Errorf("Effort = %q, want high (sticky across a turn_context that omits effort)", rec.Effort)
	}
	if rec.Model != "gpt-a" {
		t.Errorf("Model = %q, want gpt-a", rec.Model)
	}
}

// Regression (bug #4, VAL-DATA-CODEX-001): backup exclusion is scoped to path
// segments UNDER the scanned root. An ancestor directory containing "copy"
// (e.g. a home dir "copycat") must NOT exclude every session, while true backup
// dirs under the root are still excluded.
func TestParseCodex_AncestorCopyNotExcluded(t *testing.T) {
	// Root whose ANCESTOR segment "copycat" contains "copy".
	root := filepath.Join(t.TempDir(), "copycat", ".codex", "sessions")
	write := func(rel, model string, total int) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		line := `{"type":"turn_context","payload":{"model":"` + model + `","effort":"high"}}` + "\n" +
			`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":` + itoaCodex(total) + `}}}}`
		if err := os.WriteFile(p, []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A good session, plus two genuine backup dirs UNDER the root.
	write("2026/01/01/rollout-good.jsonl", "gpt-good", 42)
	write("sessions_backup_9/2026/rollout-bak.jsonl", "gpt-bak", 999)
	write("sessions copy update/2026/rollout-cp.jsonl", "gpt-cp", 888)

	recs, err := ParseCodex(root)
	if err != nil {
		t.Fatalf("ParseCodex: %v", err)
	}
	if len(recs) != 1 {
		t.Fatalf("record count = %d, want 1 (ancestor 'copycat' must not exclude the good session; backups excluded)", len(recs))
	}
	if recs[0].Model != "gpt-good" || recs[0].TotalTokens != 42 {
		t.Errorf("got %+v, want the gpt-good session total 42", recs[0])
	}
}

// itoaCodex renders a non-negative int without a strconv import in this file.
func itoaCodex(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// VAL-DATA-CODEX-001/002 evidence: a real run over ~/.codex/sessions/**
// produces a nonzero token total with distinct models/efforts.
func TestParseCodex_RealLogs(t *testing.T) {
	roots := DefaultCodexRoots()
	if len(roots) == 0 {
		t.Skip("no home dir")
	}
	recs, err := ParseCodex() // default roots = the live machine
	if err != nil {
		t.Fatalf("ParseCodex(real): %v", err)
	}
	if len(recs) == 0 {
		t.Skip("no Codex sessions on this machine")
	}
	agg := Summarize(recs)
	if agg.Total.TotalTokens <= 0 {
		t.Fatalf("real Codex total tokens = %d, want > 0", agg.Total.TotalTokens)
	}
	t.Logf("real Codex: %d sessions, %d models, total %d tokens (input %d, cached %d, output %d, reasoning %d)",
		agg.Total.Records, len(agg.ByModel), agg.Total.TotalTokens,
		agg.Total.InputTokens, agg.Total.CacheReadTokens, agg.Total.OutputTokens, agg.Total.ReasoningTokens)
	for _, m := range agg.Models() {
		b := agg.ByModel[m]
		t.Logf("  model %-24s total %d", m, b.TotalTokens)
	}
	for eff, b := range agg.ByEffort {
		t.Logf("  effort %-8s total %d", eff, b.TotalTokens)
	}
}
