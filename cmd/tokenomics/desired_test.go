package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tokenomics/internal/core/snapshot"
	"tokenomics/internal/core/testutil/goldentest"
	"tokenomics/internal/wire"
)

// runDesiredCmd drives `desired <args>` and returns (exit, stdout).
func runDesiredCmd(t *testing.T, args ...string) (int, string) {
	t.Helper()
	outF, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer outF.Close()
	errF, _ := os.CreateTemp(t.TempDir(), "err")
	defer errF.Close()
	code := dispatchDesired(args, outF, errF)
	b, _ := os.ReadFile(outF.Name())
	return code, string(b)
}

func writeJSONFile(t *testing.T, dir, name string, v any) string {
	t.Helper()
	b, _ := json.MarshalIndent(v, "", "  ")
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// checkGolden compares got against testdata/<rel> through the single repo helper
// (VAL-GOLDEN-001). These desired-state goldens predate the testdata/golden
// layout, so they are compared in place via AssertFile.
func checkGolden(t *testing.T, rel, got string) {
	t.Helper()
	goldentest.AssertFile(t, []byte(got), filepath.Join("testdata", rel))
}

func unitA() wire.DesiredState {
	return wire.DesiredState{
		SchemaVersion: "ds1", ConfigID: "cfg-baseline", Rev: "reva", Version: 10,
		Policy: wire.Policy{Version: 2, Organization: "acme", Tools: []wire.ToolPolicy{
			{ID: "plan-arbitrage", Desired: boolPtr(true)},
			{ID: "codex-utilization", Desired: boolPtr(true)},
		}},
		Sensitivity: wire.SensitivityPolicy{DefaultSensitive: true, NonSensitiveRepos: []string{"github.com/acme/*"}, RequiredAuthForSensitive: []string{"api"}},
		Window:      wire.DeployWindow{Days: []int{1, 2, 3, 4, 5}, Start: "22:00", End: "06:00", TZ: "device-local"},
	}
}

func unitB() wire.DesiredState {
	return wire.DesiredState{
		SchemaVersion: "ds1", ConfigID: "cfg-baseline", Rev: "revb", Version: 11,
		Policy: wire.Policy{Version: 2, Organization: "acme", Tools: []wire.ToolPolicy{
			{ID: "plan-arbitrage", Desired: boolPtr(true)},
			{ID: "auto-compaction", Desired: boolPtr(true)},
		}},
		Sensitivity: wire.SensitivityPolicy{DefaultSensitive: true, NonSensitiveRepos: []string{"github.com/acme/*", "github.com/acme-labs/*"}, RequiredAuthForSensitive: []string{"api", "enterprise"}},
		Window:      wire.DeployWindow{Days: []int{1, 2, 3, 4, 5}, Start: "22:00", End: "06:00", TZ: "device-local"},
	}
}

// VAL: CLI diff golden — structured diff of two DesiredState units.
func TestDesiredDiff_Golden(t *testing.T) {
	dir := t.TempDir()
	a := writeJSONFile(t, dir, "a.json", unitA())
	b := writeJSONFile(t, dir, "b.json", unitB())
	code, out := runDesiredCmd(t, "diff", "--from", a, "--to", b)
	if code != 0 {
		t.Fatalf("diff exit=%d", code)
	}
	checkGolden(t, "desired/diff.golden", out)
	// Spot-check the human-relevant deltas are present.
	for _, want := range []string{`"version"`, `"auto-compaction"`, `"added"`, `"codex-utilization"`, `"removed"`, `"enterprise"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("diff output missing %q:\n%s", want, out)
		}
	}
}

// VAL: CLI dry-run golden — the reconcile plan a desired produces against a
// captured snapshot, WITHOUT applying.
func TestDesiredDryRun_Golden(t *testing.T) {
	dir := t.TempDir()
	// Snapshot: plan-arbitrage present, codex-utilization absent → one ensure step.
	snap := snapshot.Snapshot{
		Catalog: []snapshot.CatalogEntry{
			{ID: "plan-arbitrage", Title: "Plan arbitrage", Present: true, EffectiveMultiplier: 2.0, TokenMultiplier: 2.0, CostMultiplier: 1.0, ActionOptions: []string{}},
			{ID: "codex-utilization", Title: "Codex", Present: false, EffectiveMultiplier: 1.25, TokenMultiplier: 1.25, CostMultiplier: 1.0, ActionOptions: []string{}},
		},
	}
	snapPath := writeJSONFile(t, dir, "snap.json", snap)
	desPath := writeJSONFile(t, dir, "desired.json", unitA())

	code, out := runDesiredCmd(t, "dry-run", "--desired", desPath, "--snapshot", snapPath)
	if code != 0 {
		t.Fatalf("dry-run exit=%d\n%s", code, out)
	}
	checkGolden(t, "desired/dryrun.golden", out)
	// The plan must ensure the absent required rec and noop the present one.
	if !strings.Contains(out, `"ensure"`) || !strings.Contains(out, `"actionable": 1`) {
		t.Fatalf("dry-run plan wrong:\n%s", out)
	}
}

// VAL: author emits a canonical UNSIGNED DesiredState from a policy file.
func TestDesiredAuthor(t *testing.T) {
	dir := t.TempDir()
	pol := "version: 2\norganization: acme\ntools:\n  - id: plan-arbitrage\n    state: required\n  - id: codex-utilization\n    state: forbidden\nsensitivity:\n  default_sensitive: true\n  non_sensitive_repos:\n    - github.com/acme/*\n  required_auth_for_sensitive:\n    - api\n"
	polPath := filepath.Join(dir, "tokenomic_choices.yml")
	if err := os.WriteFile(polPath, []byte(pol), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out := runDesiredCmd(t, "author", "--policy", polPath, "--config-id", "cfg-x", "--version", "3")
	if code != 0 {
		t.Fatalf("author exit=%d\n%s", code, out)
	}
	var d wire.DesiredState
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("author output not valid DesiredState JSON: %v\n%s", err, out)
	}
	if d.ConfigID != "cfg-x" || d.Version != 3 || d.SchemaVersion != "ds1" {
		t.Fatalf("author header wrong: %+v", d)
	}
	if len(d.Sig) != 0 || d.SignedBy != "" {
		t.Fatal("author must NOT sign (SignedBy/Sig must be empty)")
	}
	// required → desired true; forbidden → desired false.
	got := map[string]bool{}
	for _, tp := range d.Policy.Tools {
		if tp.Desired != nil {
			got[tp.ID] = *tp.Desired
		}
	}
	if !got["plan-arbitrage"] || got["codex-utilization"] {
		t.Fatalf("author tool mapping wrong: %v", got)
	}
	if !d.Sensitivity.DefaultSensitive || len(d.Sensitivity.NonSensitiveRepos) != 1 {
		t.Fatalf("author sensitivity wrong: %+v", d.Sensitivity)
	}
}
