package config

import (
	"testing"
	"time"
)

// TestModel_DatedSuffixFallback pins the dated-release-ID normalization:
// harness logs record IDs like "claude-haiku-4-5-20251001", the catalog
// carries one row per family, and lookup must bridge the two — without ever
// truncating a versioned family name like "claude-sonnet-4-6".
func TestModel_DatedSuffixFallback(t *testing.T) {
	cfg, err := Default()
	if err != nil {
		t.Fatalf("Default: %v", err)
	}
	cases := []struct {
		name     string
		lookup   string
		wantOK   bool
		wantName string // resolved catalog row when wantOK
	}{
		{"dated haiku falls back to family row", "claude-haiku-4-5-20251001", true, "claude-haiku-4-5"},
		{"dated opus falls back to family row", "claude-opus-4-8-20260101", true, "claude-opus-4-8"},
		{"exact versioned family name found", "claude-sonnet-4-6", true, "claude-sonnet-4-6"},
		{"exact family name still exact", "claude-haiku-4-5", true, "claude-haiku-4-5"},
		{"unknown versioned name never stripped", "claude-sonnet-9-9", false, ""},
		{"4-digit suffix is not a date", "claude-haiku-4-5-2025", false, ""},
		{"non-digit in suffix is not a date", "claude-haiku-4-5-2025100a", false, ""},
		{"bare dated suffix has no family", "-20251001", false, ""},
		{"unknown family with dated suffix", "claude-nope-1-0-20251001", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, ok := cfg.Model(tc.lookup)
			if ok != tc.wantOK {
				t.Fatalf("Model(%q) ok = %v, want %v", tc.lookup, ok, tc.wantOK)
			}
			if ok && m.Name != tc.wantName {
				t.Fatalf("Model(%q) resolved to %q, want %q", tc.lookup, m.Name, tc.wantName)
			}
		})
	}
}

// TestModel_ExactRowBeatsDatedAlias pins precedence: when the catalog carries
// BOTH a dated row and its family row, the exact dated row wins — a table
// author can still price a specific snapshot differently from its family.
func TestModel_ExactRowBeatsDatedAlias(t *testing.T) {
	cfg := Config{Models: []Model{
		{Name: "m", Provider: "claude", Prices: []ModelPrice{{InputPerMTok: 1}}},
		{Name: "m-20250101", Provider: "claude", Prices: []ModelPrice{{InputPerMTok: 99}}},
	}}
	m, ok := cfg.Model("m-20250101")
	if !ok {
		t.Fatal("Model(m-20250101) not found")
	}
	if got := m.Prices[0].InputPerMTok; got != 99 {
		t.Fatalf("exact dated row should win: got input %v, want 99", got)
	}
}

// TestPriceAt_DatedIDFlowsThrough pins that the normalization reaches the
// price path callers actually use: a dated ID prices identically to its
// family row at the same instant.
func TestPriceAt_DatedIDFlowsThrough(t *testing.T) {
	cfg, err := Default()
	if err != nil {
		t.Fatalf("Default: %v", err)
	}
	at := time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC)
	family, ok := cfg.PriceAt("claude-haiku-4-5", at)
	if !ok {
		t.Fatal("PriceAt(claude-haiku-4-5) not found")
	}
	dated, ok := cfg.PriceAt("claude-haiku-4-5-20251001", at)
	if !ok {
		t.Fatal("PriceAt(claude-haiku-4-5-20251001) not found via dated fallback")
	}
	if dated != family {
		t.Fatalf("dated ID priced %+v, family row priced %+v — must match", dated, family)
	}
}

// TestDefault_SonnetFourSixPriced pins the catalog row this fix added: the
// real-usage model claude-sonnet-4-6 must carry the $3/$15 list price with
// standard cache derivatives, so it never lands in unpriced_models again.
func TestDefault_SonnetFourSixPriced(t *testing.T) {
	cfg, err := Default()
	if err != nil {
		t.Fatalf("Default: %v", err)
	}
	p, ok := cfg.PriceAt("claude-sonnet-4-6", time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC))
	if !ok {
		t.Fatal("PriceAt(claude-sonnet-4-6) not found — catalog row missing")
	}
	want := ModelPrice{
		Effective:           p.Effective, // pinned separately below
		InputPerMTok:        3,
		OutputPerMTok:       15,
		CacheReadPerMTok:    0.3,
		CacheWrite5mPerMTok: 3.75,
		CacheWrite1hPerMTok: 6,
	}
	if p != want {
		t.Fatalf("claude-sonnet-4-6 price = %+v, want %+v", p, want)
	}
	if got := p.Effective.Format("2006-01-02"); got != "2026-01-01" {
		t.Fatalf("claude-sonnet-4-6 effective = %s, want 2026-01-01", got)
	}
}
