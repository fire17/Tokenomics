package wire

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tokenomics/internal/core/testutil/goldentest"
)

// reportFieldsGoldenHeader is the frozen preamble of report_fields.golden. The
// byte-golden below renders this header followed by ReportFields verbatim, so
// the committed file is reproduced exactly and any silent field add/rename/
// reorder turns TestReportFieldsGolden red (VAL-GOLDEN-007).
const reportFieldsGoldenHeader = `# wire.ReportFields — the FROZEN telemetry allowlist (DESIGN §9 / RES-8, P18).
# One allowlisted, scope-prefixed field per line, in ReportFields order. This is
# the T2-frozen privacy oracle: adding, removing, or renaming a field fails
# TestReportFieldsAllowlist until this golden + a version bump land. There is NO
# catch-all entry, and no NEVER-tier field (secrets/paths/prompts/file-contents/
# env-values/Organization) appears here.
`

// renderReportFieldsGolden emits the canonical report_fields.golden bytes:
// the frozen header then one allowlisted field per line, in ReportFields order.
func renderReportFieldsGolden() []byte {
	var b strings.Builder
	b.WriteString(reportFieldsGoldenHeader)
	for _, f := range ReportFields {
		b.WriteString(f)
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

// TestReportFieldsGolden byte-freezes the wire.ReportFields allowlist through the
// single repo helper (VAL-GOLDEN-007 / VAL-GOLDEN-001). UsageReport.cost is
// server-derived from consented usage tokens, so it adds NO allowlist entry —
// the golden must never gain a cost field.
func TestReportFieldsGolden(t *testing.T) {
	goldentest.AssertFile(t, renderReportFieldsGolden(), filepath.Join("testdata", "report_fields.golden"))
}

func readReportGolden(t *testing.T) []string {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "report_fields.golden"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		lines = append(lines, line)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

// TestReportFieldsAllowlist (VAL-WIRE-006): wire.ReportFields equals the
// T2-frozen report_fields.golden exactly. Adding/removing/renaming a field fails.
func TestReportFieldsAllowlist(t *testing.T) {
	want := readReportGolden(t)
	if len(ReportFields) != len(want) {
		t.Fatalf("ReportFields len: got %d, want %d", len(ReportFields), len(want))
	}
	for i, f := range ReportFields {
		if f != want[i] {
			t.Errorf("ReportFields[%d]: got %q, want %q", i, f, want[i])
		}
	}
	// No duplicates.
	seen := map[string]bool{}
	for _, f := range ReportFields {
		if seen[f] {
			t.Errorf("duplicate ReportFields entry: %q", f)
		}
		seen[f] = true
	}
}

// TestReportFieldsNoNever (VAL-WIRE-006 negative): the enumeration contains NONE
// of the structurally-excluded NEVER tokens (secrets/keys/keychain/paths/prompts/
// responses/file contents/env values/Organization), case-insensitively, and no
// wildcard catch-all.
func TestReportFieldsNoNever(t *testing.T) {
	never := []string{
		"secret", "api_key", "apikey", "keychain", "credential",
		".path", "prompt", "response_text", "raw_text",
		"file_content", "file_contents", "env_var", "envvar", "organization",
	}
	for _, f := range ReportFields {
		lf := strings.ToLower(f)
		for _, tok := range never {
			if strings.Contains(lf, tok) {
				t.Errorf("ReportFields entry %q contains NEVER token %q", f, tok)
			}
		}
		if strings.ContainsAny(f, "*") || strings.Contains(lf, "catch") || lf == "all" {
			t.Errorf("ReportFields entry %q looks like a catch-all", f)
		}
	}
}

// TestReportFieldsScopePartition (VAL-WIRE-006): every entry is prefixed by
// exactly one of the five consent scopes — the enumeration partitions cleanly
// with no unscoped/catch-all field.
func TestReportFieldsScopePartition(t *testing.T) {
	if len(ReportScopes) != 5 {
		t.Fatalf("ReportScopes: got %d, want 5", len(ReportScopes))
	}
	counts := map[string]int{}
	for _, f := range ReportFields {
		scope, ok := FieldScope(f)
		if !ok {
			t.Errorf("field %q resolves to no consent scope", f)
			continue
		}
		counts[scope]++
	}
	for _, s := range ReportScopes {
		if counts[s] == 0 {
			t.Errorf("scope %q has no fields", s)
		}
	}
	// A non-allowlisted field has no scope.
	if _, ok := FieldScope("inventory.harnesses.path"); ok {
		t.Error("FieldScope resolved a non-allowlisted field")
	}
}

// TestFilterReportEmitsNoKeyOutsideAllowlist (VAL-WIRE-006): a report built from a
// full snapshot (allowed keys + every NEVER-tier key) passed through FilterReport
// emits ONLY allowlisted keys — the serialization chokepoint drops everything
// else.
func TestFilterReportEmitsNoKeyOutsideAllowlist(t *testing.T) {
	full := map[string]any{}
	// Every allowlisted field present.
	for _, f := range ReportFields {
		full[f] = "value"
	}
	// Plus NEVER-tier keys a naive full-snapshot dump might include.
	never := []string{
		"inventory.harnesses.path",
		"secret.api_key",
		"keychain.contents",
		"prompt.raw_text",
		"response.raw_text",
		"file.contents",
		"env.HOME",
		"policy.organization_freetext",
		"credentials.token_value",
	}
	for _, k := range never {
		full[k] = "LEAK"
	}

	out := FilterReport(full)

	if len(out) != len(ReportFields) {
		t.Errorf("FilterReport emitted %d keys, want %d (allowlist size)", len(out), len(ReportFields))
	}
	for k := range out {
		if !AllowedField(k) {
			t.Errorf("FilterReport emitted non-allowlisted key %q", k)
		}
	}
	for _, k := range never {
		if _, present := out[k]; present {
			t.Errorf("FilterReport leaked NEVER key %q", k)
		}
	}
	// Every allowlisted field survives.
	for _, f := range ReportFields {
		if _, present := out[f]; !present {
			t.Errorf("FilterReport dropped allowlisted field %q", f)
		}
	}
}
