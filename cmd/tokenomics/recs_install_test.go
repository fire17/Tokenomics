package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"tokenomics/internal/core/install"
)

// The dry-run plan verb prints a plan and exits 0 — through the real run()
// entrypoint, on a hermetic HOME.
func TestRecsInstall_DryRunPlan(t *testing.T) {
	hermeticHome(t)

	code, out, errOut := captureRun(t, "recs", "install", "semble", "--dry-run")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut)
	}
	for _, want := range []string{"DRY RUN", "steps:", "activation check", "harness writes", "consent-gated"} {
		if !strings.Contains(out, want) {
			t.Errorf("plan output missing %q\n%s", want, out)
		}
	}
	// Flags may precede the id too.
	if code, _, errOut = captureRun(t, "recs", "install", "--dry-run", "ponytail"); code != 0 {
		t.Fatalf("flags-before-id form: exit=%d stderr=%s", code, errOut)
	}
}

// --json emits the typed plan; it is valid JSON, byte-deterministic across runs,
// and it never leaks a host-absolute path (plans carry home-relative paths only).
func TestRecsInstall_JSONShapeAndDeterminism(t *testing.T) {
	hermeticHome(t)

	code, out, errOut := captureRun(t, "recs", "install", "caveman", "--json")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut)
	}
	var p install.Plan
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatalf("plan is not valid JSON: %v\n%s", err, out)
	}
	if p.PlanVersion != install.PlanVersion || p.RecID != "caveman" || !p.DryRun {
		t.Errorf("plan header wrong: %+v", p)
	}
	if len(p.Steps) == 0 || p.PlanHash == "" {
		t.Error("plan has no steps or no hash")
	}
	if !p.ConsentRequired || len(p.HarnessWrites) == 0 {
		t.Error("a plugin install writes harness paths but the plan did not require consent")
	}
	home, _ := os.UserHomeDir()
	if home != "" && strings.Contains(out, home) {
		t.Error("plan leaked a host-absolute home path")
	}

	_, out2, _ := captureRun(t, "recs", "install", "caveman", "--json")
	if out != out2 {
		t.Error("plan JSON is not byte-deterministic across runs")
	}
}

// The safety contract: --execute is refused, and NOTHING is written anywhere —
// not the harness, not even the tool's own config dir.
func TestRecsInstall_ExecuteRefusedAndWritesNothing(t *testing.T) {
	hermeticHome(t)
	home := os.Getenv("HOME")

	before := treeSnapshot(t, home)

	code, out, errOut := captureRun(t, "recs", "install", "semble", "--execute")
	if code != 2 {
		t.Fatalf("--execute exit=%d, want 2 (refused)\nstdout=%s\nstderr=%s", code, out, errOut)
	}
	if !strings.Contains(errOut, "refused") || !strings.Contains(errOut, "P2A-INSTALL-ENGINE.md") {
		t.Errorf("refusal is not self-explaining: %s", errOut)
	}
	if code, _, errOut = captureRun(t, "recs", "install", "semble", "--dry-run=false"); code != 2 {
		t.Errorf("--dry-run=false exit=%d, want 2; stderr=%s", code, errOut)
	}
	// Even the plain dry-run must not write.
	if code, _, _ = captureRun(t, "recs", "install", "semble"); code != 0 {
		t.Fatalf("dry-run exit=%d", code)
	}

	if after := treeSnapshot(t, home); after != before {
		t.Errorf("recs install mutated the filesystem:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestRecsInstall_ErrorPaths(t *testing.T) {
	hermeticHome(t)
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"unknown rec", []string{"recs", "install", "no-such-rec"}},
		{"unspecced rec", []string{"recs", "install", "plan-arbitrage"}}, // a real catalog rec with no spec yet
		{"no id", []string{"recs", "install"}},
		{"two ids", []string{"recs", "install", "semble", "caveman"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if code, _, _ := captureRun(t, tc.args...); code != 2 {
				t.Errorf("exit=%d, want 2", code)
			}
		})
	}
}

// treeSnapshot lists every path under root — the cheap "nothing was written" proof.
func treeSnapshot(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // an unreadable path is not this test's business
		}
		b.WriteString(p)
		if info != nil && !info.IsDir() {
			b.WriteString("\t" + strconv.FormatInt(info.Size(), 10))
		}
		b.WriteString("\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}
