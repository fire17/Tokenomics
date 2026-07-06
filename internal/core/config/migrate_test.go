package config

import (
	"os"
	"path/filepath"
	"testing"
)

// futureConfig is an economics table written by a hypothetical FUTURE tokenomics:
// an unknown schema_version, a field this build understands (with a distinctive,
// non-default value), an unknown future field, and a valid model. The whole thing
// must survive a load by THIS build unchanged.
const futureConfig = `{
	"schema_version": "999",
	"tokenizer_ratio": 0.4242,
	"credits_per_usd": 137,
	"unknown_future_field": {"nested": [1, 2, 3]},
	"models": [
		{"name": "future-model", "prices": [
			{"effective": "2030-01-01", "input_per_mtok": 1.5, "output_per_mtok": 7.5}
		]}
	]
}`

// TestMigrate_FutureSchemaVersionNotDiscarded is the regression guard for the
// user-data-loss failure mode the migration seam closes: a config written by a
// FUTURE tokenomics (an unknown schema_version) that carries a field this build
// understands AND an unknown future field must be preserved as-is — NEVER
// silently replaced by the embedded defaults. Forward-tolerance: parse what we
// understand, keep the rest, warn (never reject).
//
// Before the seam this passed only incidentally (encoding/json is lenient by
// default); the seam makes forward-tolerance an explicit, tested contract so a
// future stricter change to the load path cannot silently reintroduce the
// discard-to-defaults path.
func TestMigrate_FutureSchemaVersionNotDiscarded(t *testing.T) {
	got, err := Parse([]byte(futureConfig))
	if err != nil {
		t.Fatalf("Parse(future) = %v, want no error (a newer version must be tolerated, not rejected)", err)
	}
	if got.SchemaVersion != "999" {
		t.Errorf("SchemaVersion = %q, want %q preserved (not overwritten)", got.SchemaVersion, "999")
	}
	if !approx(got.TokenizerRatio, 0.4242) {
		t.Errorf("TokenizerRatio = %v, want 0.4242 preserved (not reset to a default)", got.TokenizerRatio)
	}
	if !approx(got.CreditsPerUSD, 137) {
		t.Errorf("CreditsPerUSD = %v, want 137 preserved", got.CreditsPerUSD)
	}
	if _, ok := got.Model("future-model"); !ok {
		t.Errorf("future-model dropped on load; models = %+v", got.Models)
	}
	// Emphatically NOT the embedded default: if it had degraded, tokenizer_ratio
	// would equal the default's.
	if def := MustDefault(); approx(got.TokenizerRatio, def.TokenizerRatio) {
		t.Errorf("future config degraded to the embedded default (tokenizer_ratio = %v == default)", got.TokenizerRatio)
	}
}

// TestLoadOrDefault_FutureFileNotDiscarded exercises the closest thing to the
// real failure mode: a future-versioned economics.json sitting on disk at the
// user's config path must be LOADED (preserved), never swapped for the embedded
// default. LoadOrDefault falls back to the default ONLY when the file is absent —
// a present-but-future file is used as-is.
func TestLoadOrDefault_FutureFileNotDiscarded(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "economics.json")
	if err := os.WriteFile(path, []byte(futureConfig), 0o600); err != nil {
		t.Fatalf("seed future config: %v", err)
	}

	cfg, src, err := LoadOrDefault(path)
	if err != nil {
		t.Fatalf("LoadOrDefault(future file) = %v, want no error", err)
	}
	if src != path {
		t.Errorf("source = %q, want the user file %q (not the embedded default)", src, path)
	}
	if cfg.SchemaVersion != "999" || !approx(cfg.TokenizerRatio, 0.4242) {
		t.Errorf("future file not preserved on disk load: schema=%q tokenizer=%v", cfg.SchemaVersion, cfg.TokenizerRatio)
	}
}

// TestMigrate_StampsCurrentOnEmpty proves an unstamped (schema_version-less)
// document loads with the current SchemaVersion filled in — in memory only, so
// no file is rewritten. A loaded table always reports which contract it meets.
func TestMigrate_StampsCurrentOnEmpty(t *testing.T) {
	// No schema_version key at all.
	got, err := Parse([]byte(`{"tokenizer_ratio": 1.3, "credits_per_usd": 100}`))
	if err != nil {
		t.Fatalf("Parse(unstamped) = %v", err)
	}
	if got.SchemaVersion != SchemaVersion {
		t.Errorf("SchemaVersion = %q, want it stamped to %q", got.SchemaVersion, SchemaVersion)
	}
}

// TestMigrate_GarbageStillErrors proves the seam does NOT convert malformed input
// into a silent default: genuinely broken JSON still surfaces the parse error
// (the existing malformed-document contract), which is the caller's cue to
// preserve the user's file rather than overwrite it.
func TestMigrate_GarbageStillErrors(t *testing.T) {
	for _, bad := range []string{`not json`, `{`, `{"models":`, `{"schema_version":`} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("Parse(%q) = nil error, want the malformed-document error (never a silent default)", bad)
		}
	}
}

// TestMigrate_NoOpForCurrentAndEmpty proves Migrate leaves current/empty/absent
// versions untouched (no spurious rewrite) and classifies newer-vs-unrecognized
// honestly.
func TestMigrate_NoOpForCurrentAndEmpty(t *testing.T) {
	for _, in := range []string{`{"schema_version":"1"}`, `{"schema_version":""}`, `{"tokenizer_ratio":1.1}`, `not json`} {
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
		t.Errorf("schemaIsNewer(abc, %q) = true, want false (non-numeric is unrecognized, not newer)", SchemaVersion)
	}
}
