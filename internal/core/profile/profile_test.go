package profile

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// withTempConfig points $XDG_CONFIG_HOME at a temp dir so Save/Load/Exists
// operate on a hermetic tool config dir (never the real ~/.config), and returns
// the resolved profile path.
func withTempConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	path, err := Path()
	if err != nil {
		t.Fatalf("Path: %v", err)
	}
	return path
}

func sample() Profile {
	return Profile{
		SchemaVersion:  SchemaVersion,
		CreatedAt:      time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC),
		UpdatedAt:      time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC),
		BaselineModel:  "claude-opus-4-8",
		BaselineEffort: "high",
		PreferredStack: []string{"claude-opus-4-8", "gpt-5.5", "claude-haiku-4-5"},
		PrimaryDriver:  "claude",
		CrossHarness:   "codex",
		CrossFrequency: "weekly",
		Harnesses: []HarnessAuth{
			{Name: "claude", AuthMode: "oauth", Plan: "Max 20x", Source: SourceDetected},
			{Name: "codex", AuthMode: "oauth", Plan: "Plus", Source: SourceManual},
		},
	}
}

func TestRoundTrip(t *testing.T) {
	in := sample()
	data, err := in.JSON()
	if err != nil {
		t.Fatal(err)
	}
	out, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Errorf("round-trip mismatch:\n in=%+v\nout=%+v", in, out)
	}
}

// FLOW-001 persistence: Save writes ONLY under the tool config dir, at the
// expected path, and the file reflects the answers.
func TestSave_WritesUnderConfigDirOnly(t *testing.T) {
	want := withTempConfig(t)

	got, err := Save(sample(), time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if got != want {
		t.Errorf("Save wrote %q, want %q", got, want)
	}
	// It must be inside <XDG>/tokenomics — never a harness dir.
	if !strings.Contains(got, filepath.Join("tokenomics", FileName)) {
		t.Errorf("profile path %q not under tokenomics config dir", got)
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("read written profile: %v", err)
	}
	for _, want := range []string{`"baseline_model": "claude-opus-4-8"`, `"cross_harness": "codex"`, `"plan": "Max 20x"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("written profile missing %q\n%s", want, data)
		}
	}
	// No secret values: perm is 0600.
	fi, _ := os.Stat(got)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("profile perm = %v, want 0600", fi.Mode().Perm())
	}
}

// FLOW-001 gating: Exists is false before a Save and true after — the signal
// the entrypoint uses to decide first-run vs skip.
func TestExists_FalseThenTrue(t *testing.T) {
	withTempConfig(t)
	if Exists() {
		t.Fatal("Exists true before any Save")
	}
	if _, err := Save(sample(), time.Now()); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if !Exists() {
		t.Error("Exists false after Save")
	}
	got, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.BaselineModel != "claude-opus-4-8" || got.CrossFrequency != "weekly" {
		t.Errorf("loaded profile lost fields: %+v", got)
	}
}

// Save stamps SchemaVersion and timestamps when unset, so a caller can persist
// a freshly-built Profile without bookkeeping.
func TestSave_StampsVersionAndTimestamps(t *testing.T) {
	withTempConfig(t)
	now := time.Date(2026, 7, 1, 9, 30, 0, 0, time.UTC)
	if _, err := Save(Profile{BaselineModel: "x"}, now); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.SchemaVersion != SchemaVersion {
		t.Errorf("SchemaVersion = %q, want %q", got.SchemaVersion, SchemaVersion)
	}
	if !got.CreatedAt.Equal(now) || !got.UpdatedAt.Equal(now) {
		t.Errorf("timestamps not stamped: created=%v updated=%v", got.CreatedAt, got.UpdatedAt)
	}
}
