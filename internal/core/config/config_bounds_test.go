package config

import (
	"runtime"
	"strings"
	"testing"
)

// VAL-CORE-003: config.Parse bounds input via io.LimitReader — an at-cap valid
// document parses, a document one byte over the cap is refused with an explicit
// "too large"-class error rather than read unbounded.
func TestConfigParseByteCap(t *testing.T) {
	valid := string(DefaultJSON())
	if len(valid) > maxConfigBytes {
		t.Fatalf("test setup: default economics.json (%d) already over cap", len(valid))
	}
	// JSON ignores trailing whitespace after the top-level value, so padding with
	// spaces up to exactly the cap keeps the document valid AND at the cap.
	atCap := valid + strings.Repeat(" ", maxConfigBytes-len(valid))
	if len(atCap) != maxConfigBytes {
		t.Fatalf("test setup: atCap len %d != cap %d", len(atCap), maxConfigBytes)
	}
	if _, err := Parse([]byte(atCap)); err != nil {
		t.Fatalf("at-cap valid config must parse, got: %v", err)
	}

	over := atCap + " " // maxConfigBytes + 1
	_, err := Parse([]byte(over))
	if err == nil {
		t.Fatal("config one byte over the cap must be refused")
	}
	if !strings.Contains(err.Error(), "too large") {
		t.Fatalf("want a too-large-class error, got: %v", err)
	}
}

// VAL-CORE-003: Parse's own peak allocation stays within a fixed ceiling
// independent of an arbitrarily long over-cap input.
func TestConfigParseByteCap_BoundedAllocation(t *testing.T) {
	measure := func(inputLen int) uint64 {
		data := make([]byte, inputLen) // over-cap → rejected before json.Unmarshal
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		if _, err := Parse(data); err == nil {
			t.Fatalf("input of %d bytes is over cap and must be refused", inputLen)
		}
		runtime.ReadMemStats(&m1)
		return m1.TotalAlloc - m0.TotalAlloc
	}
	small := measure(maxConfigBytes * 2)
	large := measure(maxConfigBytes * 8)
	ceiling := uint64(8 * maxConfigBytes)
	if small > ceiling || large > ceiling {
		t.Fatalf("Parse allocation scaled with input length: small=%d large=%d ceiling=%d", small, large, ceiling)
	}
}

// A malformed-but-bounded document returns a parse error (never a fabricated,
// partially-populated Config) — the honest degradation the LoadOrDefault
// fallback relies on (VAL-CORE-003 degradation note).
func TestConfigParseMalformedBoundedErrors(t *testing.T) {
	if _, err := Parse([]byte(`{"tokenizer_ratio": not-a-number}`)); err == nil {
		t.Fatal("malformed-but-bounded config must return an error, not a fabricated table")
	}
}
