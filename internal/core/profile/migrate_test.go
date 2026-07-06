package profile

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// futureProfile is a profile written by a hypothetical FUTURE tokenomics: an
// unknown schema_version, preferences this build understands (with distinctive
// values), and an unknown future field. Loading it with THIS build must preserve
// everything understood — the user must not lose their saved answers.
const futureProfile = `{
	"schema_version": "999",
	"baseline_model": "future-opus-9",
	"baseline_effort": "max",
	"primary_driver": "claude",
	"cross_harness": "codex",
	"cross_frequency": "daily",
	"tips_disabled": true,
	"unknown_future_pref": {"nested": [1, 2, 3]}
}`

// TestMigrate_FutureSchemaVersionNotDiscarded is the regression guard for the
// user-data-loss failure mode: a profile written by a FUTURE tokenomics (an
// unknown schema_version) carrying preferences this build understands AND an
// unknown future field must be preserved — NEVER silently reset to defaults or
// dropped into a fresh questionnaire. Forward-tolerance: keep what we
// understand, warn, never reject.
//
// Before the seam this passed only incidentally (encoding/json is lenient);
// the seam makes forward-tolerance an explicit, tested contract so a future
// stricter parse cannot silently flip a caller's `err == nil` guard and trigger
// an overwrite of the user's profile.
func TestMigrate_FutureSchemaVersionNotDiscarded(t *testing.T) {
	got, err := Parse([]byte(futureProfile))
	if err != nil {
		t.Fatalf("Parse(future) = %v, want no error (a newer version must be tolerated, not rejected)", err)
	}
	if got.SchemaVersion != "999" {
		t.Errorf("SchemaVersion = %q, want %q preserved (not overwritten)", got.SchemaVersion, "999")
	}
	if got.BaselineModel != "future-opus-9" {
		t.Errorf("BaselineModel = %q, want preserved (not reset to empty/default)", got.BaselineModel)
	}
	if got.BaselineEffort != "max" || got.CrossFrequency != "daily" || !got.TipsDisabled {
		t.Errorf("understood preferences lost: %+v", got)
	}
}

// TestMigrate_FutureFileRoundTripsThroughLoad exercises the real failure mode:
// a future-versioned profile.json on disk at the tool config path must LOAD
// (preserved), never be discarded. This mirrors the exact Save→edit→Load path a
// user hits after upgrading past the file's writer and downgrading back.
func TestMigrate_FutureFileRoundTripsThroughLoad(t *testing.T) {
	path := withTempConfig(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(futureProfile), 0o600); err != nil {
		t.Fatalf("seed future profile: %v", err)
	}
	got, err := Load()
	if err != nil {
		t.Fatalf("Load(future file) = %v, want no error", err)
	}
	if got.SchemaVersion != "999" || got.BaselineModel != "future-opus-9" {
		t.Errorf("future profile not preserved on disk load: schema=%q model=%q", got.SchemaVersion, got.BaselineModel)
	}
}

// TestMigrate_StampsCurrentOnEmpty proves an unstamped (schema_version-less)
// profile loads with the current SchemaVersion filled in, in memory only — no
// file rewrite. A loaded profile always reports which contract it meets.
func TestMigrate_StampsCurrentOnEmpty(t *testing.T) {
	got, err := Parse([]byte(`{"baseline_model": "x"}`))
	if err != nil {
		t.Fatalf("Parse(unstamped) = %v", err)
	}
	if got.SchemaVersion != SchemaVersion {
		t.Errorf("SchemaVersion = %q, want it stamped to %q", got.SchemaVersion, SchemaVersion)
	}
	if got.BaselineModel != "x" {
		t.Errorf("BaselineModel = %q, want preserved", got.BaselineModel)
	}
}

// TestMigrate_GarbageStillErrors proves the seam does NOT convert malformed input
// into a silent default: broken JSON still surfaces the "profile: parse" error,
// the caller's cue to preserve the file rather than overwrite it.
func TestMigrate_GarbageStillErrors(t *testing.T) {
	for _, bad := range []string{`not json`, `{`, `{"schema_version":`, `[1,2,3]`} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("Parse(%q) = nil error, want the malformed-document error (never a silent reset)", bad)
		}
	}
}

// TestMigrate_NoOpForCurrentAndEmpty proves Migrate leaves current/empty/absent
// versions untouched (no spurious rewrite) and classifies newer-vs-unrecognized
// honestly.
func TestMigrate_NoOpForCurrentAndEmpty(t *testing.T) {
	for _, in := range []string{`{"schema_version":"1"}`, `{"schema_version":""}`, `{"baseline_model":"x"}`, `not json`} {
		out, changed, err := Migrate([]byte(in))
		if err != nil {
			t.Errorf("Migrate(%q) unexpected err: %v", in, err)
		}
		if changed {
			t.Errorf("Migrate(%q) reported changed=true; the seam has no migration to run today", in)
		}
		if string(out) != in {
			t.Errorf("Migrate(%q) altered the bytes to %q; expected pass-through", in, out)
		}
	}
	if !schemaIsNewer("999", SchemaVersion) {
		t.Errorf("schemaIsNewer(999, %q) = false, want true", SchemaVersion)
	}
	if schemaIsNewer("abc", SchemaVersion) {
		t.Errorf("schemaIsNewer(abc, %q) = true, want false", SchemaVersion)
	}
}

// TestMigrate_StampedProfileSurvivesSaveReload guards the interaction with Save:
// a profile loaded through the seam (which may stamp the version in memory) still
// round-trips through Save→Load without corruption.
func TestMigrate_StampedProfileSurvivesSaveReload(t *testing.T) {
	withTempConfig(t)
	loaded, err := Parse([]byte(`{"baseline_model": "y"}`)) // unstamped → stamped to current
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := Save(loaded, time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if reloaded.SchemaVersion != SchemaVersion || reloaded.BaselineModel != "y" {
		t.Errorf("round-trip lost data: %+v", reloaded)
	}
}
