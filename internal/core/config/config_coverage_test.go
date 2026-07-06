package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewDate_UTCMidnight(t *testing.T) {
	d := NewDate(2026, time.September, 1)
	if d.Year() != 2026 || d.Month() != time.September || d.Day() != 1 {
		t.Fatalf("NewDate wrong Y/M/D: %v", d.Time)
	}
	h, m, s := d.Clock()
	if h != 0 || m != 0 || s != 0 {
		t.Errorf("NewDate not midnight: %02d:%02d:%02d", h, m, s)
	}
	if d.Location() != time.UTC {
		t.Errorf("NewDate not UTC: %v", d.Location())
	}
}

func TestDate_MarshalJSON(t *testing.T) {
	d := NewDate(2026, time.September, 1)
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	if got := string(b); got != `"2026-09-01"` {
		t.Errorf("MarshalJSON = %s, want \"2026-09-01\"", got)
	}
}

func TestDate_RoundTripJSON(t *testing.T) {
	orig := NewDate(2025, time.January, 15)
	b, err := json.Marshal(orig)
	if err != nil {
		t.Fatal(err)
	}
	var got Date
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if !got.Equal(orig.Time) {
		t.Errorf("round trip = %v, want %v", got.Time, orig.Time)
	}
}

func TestDate_UnmarshalJSON_Errors(t *testing.T) {
	// Not a string (type error from inner json.Unmarshal).
	var d Date
	if err := json.Unmarshal([]byte(`123`), &d); err == nil {
		t.Error("expected error unmarshalling non-string into Date")
	}
	// Well-formed string but not a valid date layout.
	if err := d.UnmarshalJSON([]byte(`"2026/09/01"`)); err == nil {
		t.Error("expected error for wrong date layout")
	} else if !strings.Contains(err.Error(), "invalid date") {
		t.Errorf("unexpected error text: %v", err)
	}
	// Empty / nonsense string.
	if err := d.UnmarshalJSON([]byte(`"not-a-date"`)); err == nil {
		t.Error("expected error for non-date string")
	}
}

func TestParseReader_TooLarge(t *testing.T) {
	// Build a document just over the byte cap.
	big := make([]byte, maxConfigBytes+2)
	for i := range big {
		big[i] = ' '
	}
	if _, err := Parse(big); err == nil {
		t.Fatal("expected too-large error")
	} else if !strings.Contains(err.Error(), "too large") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestParse_MalformedJSON(t *testing.T) {
	if _, err := Parse([]byte(`{ this is not json `)); err == nil {
		t.Error("expected parse error for malformed JSON")
	}
}

func TestMustDefault_OK(t *testing.T) {
	// Should not panic and returns a populated config.
	c := MustDefault()
	if len(c.Models) == 0 {
		t.Error("MustDefault returned empty config")
	}
}

func TestUserConfigPath_XDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdg-test")
	got := UserConfigPath()
	want := filepath.Join("/tmp/xdg-test", "tokenomics", "economics.json")
	if got != want {
		t.Errorf("UserConfigPath = %q, want %q", got, want)
	}
}

func TestUserConfigPath_HomeFallback(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	got := UserConfigPath()
	if got == "" {
		t.Skip("no home dir resolvable in this environment")
	}
	if !strings.HasSuffix(got, filepath.Join(".config", "tokenomics", "economics.json")) {
		t.Errorf("UserConfigPath home fallback = %q, want .../.config/tokenomics/economics.json", got)
	}
}

func TestLoad_FileNotFound(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "does-not-exist.json")
	if _, err := Load(missing); err == nil {
		t.Error("expected error loading missing file")
	}
}

func TestLoad_OK(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "economics.json")
	if err := os.WriteFile(p, DefaultJSON(), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(c.Models) == 0 {
		t.Error("Load returned empty config")
	}
}

func TestLoad_MalformedFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(p, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Error("expected parse error for malformed file")
	}
}

func TestLoadOrDefault_FileExists(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "economics.json")
	if err := os.WriteFile(p, DefaultJSON(), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, source, err := LoadOrDefault(p)
	if err != nil {
		t.Fatalf("LoadOrDefault: %v", err)
	}
	if source != p {
		t.Errorf("source = %q, want %q", source, p)
	}
	if len(cfg.Models) == 0 {
		t.Error("empty config from existing file")
	}
}

func TestLoadOrDefault_FileMissing_UsesEmbedded(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "absent.json")
	cfg, source, err := LoadOrDefault(p)
	if err != nil {
		t.Fatalf("LoadOrDefault: %v", err)
	}
	if source != "embedded default" {
		t.Errorf("source = %q, want \"embedded default\"", source)
	}
	if len(cfg.Models) == 0 {
		t.Error("embedded default empty")
	}
}

func TestLoadOrDefault_EmptyPath_UsesEmbedded(t *testing.T) {
	cfg, source, err := LoadOrDefault("")
	if err != nil {
		t.Fatalf("LoadOrDefault: %v", err)
	}
	if source != "embedded default" {
		t.Errorf("source = %q, want \"embedded default\"", source)
	}
	if len(cfg.Models) == 0 {
		t.Error("embedded default empty")
	}
}

func TestLoadOrDefault_ExistingButMalformed(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(p, []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, source, err := LoadOrDefault(p)
	if err == nil {
		t.Error("expected error for malformed existing file")
	}
	if source != p {
		t.Errorf("source = %q, want %q", source, p)
	}
}

func TestModel_PriceAt_NoRows(t *testing.T) {
	m := Model{Name: "empty"}
	if _, ok := m.PriceAt(time.Now()); ok {
		t.Error("expected ok=false for model with no price rows")
	}
}

func TestModel_PriceAt_BeforeAllRows(t *testing.T) {
	m := Model{
		Name: "x",
		Prices: []ModelPrice{
			{Effective: NewDate(2026, time.March, 1), InputPerMTok: 3},
			{Effective: NewDate(2026, time.January, 1), InputPerMTok: 1},
		},
	}
	// t precedes every row → earliest row returned (best effort).
	p, ok := m.PriceAt(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	if !ok {
		t.Fatal("expected ok")
	}
	if p.InputPerMTok != 1 {
		t.Errorf("before-all-rows returned %v, want earliest (1)", p.InputPerMTok)
	}
}

func TestConfig_PriceAt_UnknownModel(t *testing.T) {
	c := MustDefault()
	if _, ok := c.PriceAt("no-such-model", time.Now()); ok {
		t.Error("expected ok=false for unknown model")
	}
}

func TestConfig_Model_Lookup(t *testing.T) {
	c := MustDefault()
	if _, ok := c.Model("no-such-model"); ok {
		t.Error("expected not found")
	}
	if len(c.Models) > 0 {
		name := c.Models[0].Name
		if _, ok := c.Model(name); !ok {
			t.Errorf("expected to find %q", name)
		}
	}
}

func TestCreditsToUSD_ZeroRate(t *testing.T) {
	c := Config{CreditsPerUSD: 0}
	if got := c.CreditsToUSD(500); got != 0 {
		t.Errorf("zero rate => %v, want 0", got)
	}
	c.CreditsPerUSD = -5
	if got := c.CreditsToUSD(500); got != 0 {
		t.Errorf("negative rate => %v, want 0", got)
	}
}

func TestCostUSD_CreditPricedModel(t *testing.T) {
	c := Config{
		CreditsPerUSD: 100,
		Models: []Model{{
			Name:         "credits-model",
			CreditPriced: true,
			Prices: []ModelPrice{{
				Effective:    NewDate(2026, time.January, 1),
				InputPerMTok: 100, // 100 credits / MTok
			}},
		}},
	}
	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	got, err := c.CostUSD("credits-model", at, Usage{InputTokens: 1_000_000}, CostOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// 1M tokens * 100 credits/MTok = 100 credits => $1.
	if !approx(got, 1.0) {
		t.Errorf("credit-priced cost = %v, want 1.0", got)
	}
}

func TestCostUSD_ModelWithNoPriceRows(t *testing.T) {
	c := Config{
		Models: []Model{{Name: "no-prices"}},
	}
	if _, err := c.CostUSD("no-prices", time.Now(), Usage{InputTokens: 1}, CostOptions{}); err == nil {
		t.Error("expected error: model has no price rows")
	}
}

func TestCostUSD_AllModifiersCombined(t *testing.T) {
	c := MustDefault()
	at := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	u := Usage{InputTokens: 1_000_000} // opus input = $5
	got, err := c.CostUSD("claude-opus-4-8", at, u, CostOptions{Batch: true, FastMode: true, DataResidencyUS: true})
	if err != nil {
		t.Fatal(err)
	}
	// 5 * 2 (fast) * 0.5 (batch) * 1.1 (residency) = 5.5
	if !approx(got, 5.5) {
		t.Errorf("all modifiers = %v, want 5.5", got)
	}
}
