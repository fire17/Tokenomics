package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// captureRun invokes the real CLI entrypoint run() with temp-file stdout/stderr
// (temp files are never TTYs, so this also exercises the non-TTY path,
// VAL-HEADLESS-003) and returns the exit code plus captured streams.
func captureRun(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	outF, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer outF.Close()
	errF, err := os.CreateTemp(t.TempDir(), "err")
	if err != nil {
		t.Fatal(err)
	}
	defer errF.Close()

	code = run(args, outF, errF)

	readAll := func(f *os.File) string {
		if _, err := f.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	return code, readAll(outF), readAll(errF)
}

// hermeticHome points HOME + XDG_CONFIG_HOME at empty temp dirs so the engine
// does not scan the real machine's harness logs (fast + deterministic) and the
// economics config falls back to the embedded default.
func hermeticHome(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
}

// VAL-HEADLESS-001: `tokenomics report --json` emits valid snapshot JSON with
// the required sections (windows, per-model breakdown, detection, rating,
// savings) on stdout, exit 0.
func TestReport_EmitsValidSnapshotJSON(t *testing.T) {
	hermeticHome(t)
	for _, args := range [][]string{{"report", "--json"}, {"report"}} {
		code, out, errOut := captureRun(t, args...)
		if code != 0 {
			t.Fatalf("%v: exit %d, stderr=%s", args, code, errOut)
		}
		var d map[string]any
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatalf("%v: stdout is not valid JSON: %v\n%s", args, err, out)
		}
		for _, k := range []string{"windows", "harnesses", "detection", "rating", "savings"} {
			if _, ok := d[k]; !ok {
				t.Errorf("%v: snapshot JSON missing %q", args, k)
			}
		}
		// per-model breakdown lives under harnesses[].models (Codex included when present).
		hs, ok := d["harnesses"].([]any)
		if !ok {
			t.Fatalf("%v: harnesses is not an array", args)
		}
		for _, h := range hs {
			hm := h.(map[string]any)
			if _, ok := hm["models"]; !ok {
				t.Errorf("%v: harness %v missing models", args, hm["name"])
			}
		}
	}
}

// VAL-HEADLESS-003: a bad flag on a headless subcommand exits 2 (flag parse).
func TestReport_BadFlagExit2(t *testing.T) {
	hermeticHome(t)
	code, _, _ := captureRun(t, "report", "--bogus")
	if code != 2 {
		t.Fatalf("report --bogus exit = %d, want 2", code)
	}
}

// VAL-HEADLESS-002: `tokenomics policy --policy <file>` reads the desired-tool
// policy and emits a central report with per-tool desired/present/compliant.
func TestPolicy_CentralReport(t *testing.T) {
	hermeticHome(t)
	dir := t.TempDir()
	pol := filepath.Join(dir, "tokenomic_choices.yml")
	// ponytail is not installed on this machine (absent under any HOME), so a
	// desired-but-absent tool is deterministically non-compliant; caveman is
	// opted out (desired:false) so it is compliant regardless of presence.
	body := "version: 1\norganization: TestOrg\ntools:\n" +
		"  - id: ponytail\n" +
		"  - id: caveman\n    desired: false\n"
	if err := os.WriteFile(pol, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := captureRun(t, "policy", "--policy", pol)
	if code != 0 {
		t.Fatalf("policy exit %d, stderr=%s", code, errOut)
	}
	var r map[string]any
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("policy stdout not valid JSON: %v\n%s", err, out)
	}
	if r["schema_version"] != "cr2" {
		t.Errorf("schema_version = %v", r["schema_version"])
	}
	// On the report-only `policy` path the reconcile brief is nil, so the
	// `reconcile` key is omitted entirely (VAL-POLICY-018).
	if _, ok := r["reconcile"]; ok {
		t.Errorf("policy path must omit `reconcile`; got %v", r["reconcile"])
	}
	tools := r["tools"].([]any)
	if len(tools) != 2 {
		t.Fatalf("want 2 tools, got %d", len(tools))
	}
	byID := map[string]map[string]any{}
	for _, tv := range tools {
		tm := tv.(map[string]any)
		byID[tm["id"].(string)] = tm
	}
	// The compliance invariant holds for every tool: compliant == !desired || present.
	for id, tm := range byID {
		desired := tm["desired"].(bool)
		present := tm["present"].(bool)
		compliant := tm["compliant"].(bool)
		if compliant != (!desired || present) {
			t.Errorf("%s violates compliance invariant: %+v", id, tm)
		}
	}
	ponytail := byID["ponytail"]
	if ponytail["desired"] != true || ponytail["present"] != false || ponytail["compliant"] != false {
		t.Errorf("ponytail (desired, absent) should be non-compliant: %+v", ponytail)
	}
	caveman := byID["caveman"]
	if caveman["desired"] != false || caveman["compliant"] != true {
		t.Errorf("caveman (opted out) should be compliant: %+v", caveman)
	}
	// Upload never auto-fires from policy runs — honest status points at the
	// `tokenomics agent push` verb instead of the old "deferred" stub (revamp B1).
	up := r["upload"].(map[string]any)
	if up["enabled"] != false || up["status"] != "reporting-only" {
		t.Errorf("upload block wrong: %+v", up)
	}
	// Summary present with the missing list.
	sum := r["summary"].(map[string]any)
	if _, ok := sum["missing"]; !ok {
		t.Error("summary missing 'missing' field")
	}
}

// VAL-POLICY-009: `policy lint` exits 0 for a schema-valid policy and 3 for a
// schema-invalid one (drive the real CLI entrypoint under a hermetic HOME).
func TestPolicyLint_ExitCodes(t *testing.T) {
	hermeticHome(t)
	dir := t.TempDir()

	// Valid: cship is a real catalog id → it resolves → no error diagnostics.
	valid := filepath.Join(dir, "valid.yml")
	if err := os.WriteFile(valid, []byte("version: 2\ntools:\n  - id: cship\n    state: required\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := captureRun(t, "policy", "lint", "--policy", valid); code != 0 {
		t.Fatalf("valid policy lint exit = %d, want 0; stdout=%q stderr=%q", code, out, errOut)
	}

	// Invalid: every id is unknown to the catalog → no-catalog-match error → 3.
	invalid := filepath.Join(dir, "invalid.yml")
	if err := os.WriteFile(invalid, []byte("version: 2\ntools:\n  - id: totally-unknown-xyz\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := captureRun(t, "policy", "lint", "--policy", invalid); code != 3 {
		t.Fatalf("invalid policy lint exit = %d, want 3", code)
	}

	// A malformed/unreadable policy is a schema-resolution failure → 3.
	if code, _, _ := captureRun(t, "policy", "lint", "--policy", filepath.Join(dir, "nope.yml")); code != 3 {
		t.Fatalf("missing policy lint exit = %d, want 3", code)
	}
}

// VAL-HEADLESS-003: an unreadable/missing --policy path exits non-zero.
func TestPolicy_MissingFileExit1(t *testing.T) {
	hermeticHome(t)
	code, _, _ := captureRun(t, "policy", "--policy", filepath.Join(t.TempDir(), "nope.yml"))
	if code != 1 {
		t.Fatalf("policy --policy <missing> exit = %d, want 1", code)
	}
}

// VAL-HEADLESS-003: with no --policy and no policy file anywhere, exit non-zero.
func TestPolicy_NoFileFoundExit1(t *testing.T) {
	hermeticHome(t)
	t.Chdir(t.TempDir()) // cwd has no tokenomic_choices.yml
	code, _, _ := captureRun(t, "policy")
	if code != 1 {
		t.Fatalf("policy (no file) exit = %d, want 1", code)
	}
}

// VAL-HEADLESS-003: a bad flag on policy exits 2.
func TestPolicy_BadFlagExit2(t *testing.T) {
	hermeticHome(t)
	code, _, _ := captureRun(t, "policy", "--nope")
	if code != 2 {
		t.Fatalf("policy --nope exit = %d, want 2", code)
	}
}

// An unrecognized subcommand is a usage error (exit 2).
func TestUnknownSubcommandExit2(t *testing.T) {
	hermeticHome(t)
	code, _, errOut := captureRun(t, "frobnicate")
	if code != 2 {
		t.Fatalf("unknown subcommand exit = %d, want 2 (stderr=%s)", code, errOut)
	}
}

// Back-compat: the classic `--json` flag still emits the snapshot (a leading
// flag falls through to the flag-based path, not the subcommand dispatch).
func TestBareJSONFlagStillWorks(t *testing.T) {
	hermeticHome(t)
	code, out, errOut := captureRun(t, "--json")
	if code != 0 {
		t.Fatalf("--json exit %d, stderr=%s", code, errOut)
	}
	var d map[string]any
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("--json stdout not valid JSON: %v", err)
	}
}
