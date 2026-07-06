package main

import (
	"os"
	"path/filepath"
	"testing"
)

// FEATURE B: the banner font resolves flag > profile > default. resolveBannerFont
// reads the saved profile when no flag is given. This is a pure in-process unit
// test (no binary build), so it runs in the default (binary-free) test lane.
func TestResolveBannerFont_FlagOverProfileOverDefault(t *testing.T) {
	// Point the profile at a temp config dir carrying banner_font=slant.
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg := filepath.Join(dir, "tokenomics")
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "profile.json"),
		[]byte(`{"schema_version":"1","banner_font":"slant","first_run_card_seen":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := resolveBannerFont("roman"); got != "roman" {
		t.Errorf("flag should win: resolveBannerFont(roman) = %q, want roman", got)
	}
	if got := resolveBannerFont(""); got != "slant" {
		t.Errorf("no flag → profile: resolveBannerFont(\"\") = %q, want slant", got)
	}
}
