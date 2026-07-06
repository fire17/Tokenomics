package main

import (
	"testing"

	"tokenomics/internal/core/config"
)

// TestConfigGetSet covers the headless config control surface's pure logic
// (configGet/configSet/configKeys/mapField): scalars, dynamic map entries, and the
// error paths for non-numbers and unknown keys.
func TestConfigGetSet(t *testing.T) {
	cfg := config.MustDefault()

	// Scalar round-trip.
	if err := configSet(&cfg, "tokenizer_ratio", "0.83"); err != nil {
		t.Fatalf("set tokenizer_ratio: %v", err)
	}
	if v, ok := configGet(cfg, "tokenizer_ratio"); !ok || v != "0.83" {
		t.Errorf("get tokenizer_ratio = %q ok=%v, want 0.83", v, ok)
	}

	// Dynamic map entry round-trip.
	if err := configSet(&cfg, "plans.claude_pro", "5.5"); err != nil {
		t.Fatalf("set plans.claude_pro: %v", err)
	}
	if v, ok := configGet(cfg, "plans.claude_pro"); !ok || v != "5.5" {
		t.Errorf("get plans.claude_pro = %q ok=%v, want 5.5", v, ok)
	}

	// Non-number is rejected.
	if err := configSet(&cfg, "tokenizer_ratio", "abc"); err == nil {
		t.Error("set tokenizer_ratio abc should error")
	}
	// Unknown key is rejected on both get and set.
	if err := configSet(&cfg, "nope", "1"); err == nil {
		t.Error("set unknown key should error")
	}
	if _, ok := configGet(cfg, "nope"); ok {
		t.Error("get unknown key should not resolve")
	}

	// keys lists at least the four scalars.
	if keys := configKeys(cfg); len(keys) < 4 {
		t.Errorf("configKeys = %v, want >=4", keys)
	}
}
