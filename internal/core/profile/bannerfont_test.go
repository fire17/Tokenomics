package profile

import (
	"strings"
	"testing"
	"time"
)

// FEATURE B: the chosen banner font persists through Save/Load like any other
// preference, so a --font / 'f'-key choice survives across runs.
func TestBannerFont_RoundTrip(t *testing.T) {
	withTempConfig(t)

	p := sample()
	p.BannerFont = "roman"
	if _, err := Save(p, time.Now()); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.BannerFont != "roman" {
		t.Errorf("BannerFont = %q, want roman (should round-trip)", got.BannerFont)
	}

	// An unset banner font stays empty (the frontend then applies its default),
	// and omitempty keeps it out of the JSON entirely.
	data, err := sample().JSON()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "banner_font") {
		t.Errorf("empty BannerFont should be omitted from JSON, got:\n%s", data)
	}
}
