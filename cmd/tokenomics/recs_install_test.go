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

// #19 (main's ruling): a dry-run plan states what ELSE contends for the surfaces it
// touches. semble and codebase-memory-mcp both rewrite ~/.claude.json#mcpServers under
// different keys — a real needs-ordering pair from the P2b-2 collision engine.
func TestRecsInstall_CollisionWarnings(t *testing.T) {
	hermeticHome(t)

	code, out, errOut := captureRun(t, "recs", "install", "semble")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "codebase-memory-mcp") || !strings.Contains(out, "needs-ordering") {
		t.Errorf("semble's plan does not warn about its real mcpServers collision:\n%s", out)
	}
	if !strings.Contains(out, "SEQUENTIALLY") {
		t.Error("a needs-ordering pair must say what to DO about it (serialize), not just that it exists")
	}

	// The warning is advisory, not a gate: the plan is still produced, exit 0.
	// ponytail touches only its own skill dir → no collision, no warning.
	code, quiet, _ := captureRun(t, "recs", "install", "ponytail")
	if code != 0 {
		t.Fatalf("ponytail exit=%d", code)
	}
	if strings.Contains(quiet, "needs-ordering") || strings.Contains(quiet, "INCOMPATIBLE") {
		t.Errorf("ponytail collides with nothing but its plan warns anyway:\n%s", quiet)
	}
}

// The collision warnings are PROSE: they must never move the PlanHash, or a new
// catalog rec appearing next to this one would silently revoke a recorded consent.
func TestRecsInstall_CollisionWarningsDoNotMovePlanHash(t *testing.T) {
	hermeticHome(t)

	code, out, _ := captureRun(t, "recs", "install", "semble", "--json")
	if code != 0 {
		t.Fatalf("exit=%d", code)
	}
	var p install.Plan
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatal(err)
	}
	pure, err := install.PlanFor("semble") // the pure plan: no CLI-injected warnings
	if err != nil {
		t.Fatal(err)
	}
	if p.PlanHash != pure.PlanHash {
		t.Fatalf("collision warnings moved the consent key: %s != %s", p.PlanHash, pure.PlanHash)
	}
	if len(p.Warnings) <= len(pure.Warnings) {
		t.Fatal("the JSON plan did not carry the collision warnings")
	}
}
