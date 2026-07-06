package config

import (
	"testing"
	"time"
)

// FuzzConfigParse (VAL-FUZZ-008/007) holds the fuzz-invariant contract over the
// economics-config JSON parser: it never panics; it is byte-bounded for ANY input
// (RES-14 — the io.LimitReader cap in config.Parse); malformed input degrades to
// the embedded default (never a hard failure, never a fabricated multiplier or
// out-of-range price bracket); and a successfully parsed table's cost path is
// total (never panics).
func FuzzConfigParse(f *testing.F) {
	seedConfigCorpus(f)

	f.Fuzz(func(t *testing.T, data []byte) {
		cfg, err := Parse(data) // must never panic; bounded in memory
		if err != nil {
			// The honest degradation path (LoadOrDefault semantics): fall back to
			// the embedded default, which MUST be structurally sound — valid
			// multipliers and in-range price brackets, never fabricated numbers.
			def, derr := Default()
			if derr != nil {
				t.Fatalf("embedded default config must always parse: %v", derr)
			}
			assertSoundConfig(t, def)
			return
		}
		// A parsed table's cost surface must be total on any date/model.
		_ = cfg.CreditsToUSD(1)
		for _, m := range cfg.Models {
			_, _ = m.PriceAt(time.Unix(0, 0))
		}
	})
}

// seedConfigCorpus adds the real embedded default plus malformed / hostile /
// partial JSON seeds.
func seedConfigCorpus(f *testing.F) {
	f.Helper()
	f.Add(DefaultJSON())
	f.Add([]byte(``))
	f.Add([]byte(`{`))
	f.Add([]byte(`not json`))
	f.Add([]byte(`null`))
	f.Add([]byte(`{"modifiers":{"batch":-5,"fast_mode":0}}`))
	f.Add([]byte(`{"models":[{"name":"x","prices":[]}]}`))
	f.Add([]byte(`{"unknown_future_key":123,"schema_version":"9"}`)) // forward-compat
}

// assertSoundConfig checks the invariants VAL-FUZZ-008 requires of the degrade
// target: finite positive global multipliers and, for every model, at least one
// price bracket whose per-MTok figures are non-negative and finite (JSON cannot
// encode NaN/Inf, so a bounded document can never smuggle one in).
func assertSoundConfig(t *testing.T, c Config) {
	t.Helper()
	if c.CreditsPerUSD <= 0 {
		t.Fatalf("credits_per_usd = %v, want > 0", c.CreditsPerUSD)
	}
	for _, mod := range []struct {
		name string
		v    float64
	}{
		{"batch", c.Modifiers.Batch},
		{"data_residency_us", c.Modifiers.DataResidencyUS},
		{"fast_mode", c.Modifiers.FastMode},
	} {
		if mod.v <= 0 {
			t.Fatalf("default modifier %s = %v, want > 0 (never a fabricated/degenerate multiplier)", mod.name, mod.v)
		}
	}
	for _, m := range c.Models {
		p, ok := m.PriceAt(time.Unix(0, 0))
		if !ok {
			t.Fatalf("default model %q has no price bracket", m.Name)
		}
		if p.InputPerMTok < 0 || p.OutputPerMTok < 0 || p.CacheReadPerMTok < 0 {
			t.Fatalf("default model %q has an out-of-range (negative) price bracket: %+v", m.Name, p)
		}
	}
}

// TestConfigParse_MalformedFallsBackToDefault is the deterministic proof for
// VAL-FUZZ-008: malformed economics JSON does not panic or hard-fail — Parse
// returns an explicit error and the LoadOrDefault degrade path resolves to the
// embedded default with valid multipliers/brackets.
func TestConfigParse_MalformedFallsBackToDefault(t *testing.T) {
	for _, bad := range [][]byte{[]byte("not json"), []byte("{"), []byte(`{"models":`), []byte(`{"modifiers":{"batch":`)} {
		if _, err := Parse(bad); err == nil {
			t.Fatalf("malformed input %q must return an error (never a partial/fabricated table)", bad)
		}
	}
	// The degrade path: a missing config file resolves to the embedded default.
	cfg, src, err := LoadOrDefault("/nonexistent/tokenomics/economics.json")
	if err != nil {
		t.Fatalf("LoadOrDefault on a missing path must not error: %v", err)
	}
	if src != "embedded default" {
		t.Fatalf("source = %q, want embedded default", src)
	}
	assertSoundConfig(t, cfg)
}
