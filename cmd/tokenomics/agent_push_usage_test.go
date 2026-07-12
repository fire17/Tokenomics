package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/consent"
)

// writeUsageFile writes rows as the deterministic --usage-file seam.
func writeUsageFile(t *testing.T, rows []map[string]any) string {
	t.Helper()
	b, _ := json.MarshalIndent(rows, "", "  ")
	p := filepath.Join(t.TempDir(), "usage.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// grantUsageConsent writes a consents.json into dir granting the usage scope on top
// of the enrollment default (inventory only).
func grantUsageConsent(t *testing.T, dir string) {
	t.Helper()
	l := consent.Default()
	if err := l.Grant(consent.ScopeUsage); err != nil {
		t.Fatal(err)
	}
	if err := l.Save(dir, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
}

// dryRunUsage runs `agent push --dry-run` and returns the submission's top-level
// usage rows (nil when the submission carried none).
func dryRunUsage(t *testing.T, args []string) []map[string]any {
	t.Helper()
	code, out, errb := runPush(t, args)
	if code != 0 {
		t.Fatalf("dry-run exit=%d stderr=%s", code, errb)
	}
	if strings.Contains(string(out), "sk-ant-") {
		t.Fatalf("VAL-SAFETY-001: secret-shaped value leaked:\n%s", out)
	}
	var payload struct {
		Submission struct {
			Usage []map[string]any `json:"usage"`
		} `json:"submission"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatalf("parse dry-run output: %v\n%s", err, out)
	}
	return payload.Submission.Usage
}

// TestAgentPush_UsageRowsConsentGated proves the agent-side chokepoint on the
// structured per-model usage rows: attached ONLY when the device grants `usage`,
// stripped under the enrollment default (inventory-only). Both-end enforcement —
// the server re-checks at ingest (TestReport_UsageRows_* in internal/server).
func TestAgentPush_UsageRowsConsentGated(t *testing.T) {
	pushEnv(t)
	ff := writeFieldsFile(t, pushCandidate)
	uf := writeUsageFile(t, []map[string]any{
		{"model": "claude-opus-4-8", "input_tokens": 4000, "output_tokens": 2000},
		{"model": "claude-sonnet-5", "input_tokens": 1000, "output_tokens": 500},
	})

	// Granted: rows cross the chokepoint.
	granted := t.TempDir()
	grantUsageConsent(t, granted)
	rows := dryRunUsage(t, []string{"--dry-run", "--dir", granted, "--fields-file", ff, "--usage-file", uf})
	if len(rows) != 2 {
		t.Fatalf("usage rows under grant = %+v, want 2", rows)
	}
	if rows[0]["model"] != "claude-opus-4-8" {
		t.Fatalf("row[0] model = %v, want claude-opus-4-8", rows[0]["model"])
	}

	// Denied (no consents.json → enrollment default, usage OFF): rows stripped.
	denied := t.TempDir()
	if got := dryRunUsage(t, []string{"--dry-run", "--dir", denied, "--fields-file", ff, "--usage-file", uf}); got != nil {
		t.Fatalf("usage rows sent WITHOUT a usage grant: %+v", got)
	}
}
