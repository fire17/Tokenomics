package detect

import (
	"strings"
	"testing"
)

// TestShameLineDeterministic is the core contract: for a fixed seed, ShameLine
// must always return the identical {Text, ColorHint}. Repeated calls with the
// same seed are compared to guarantee test stability regardless of host RNG.
func TestShameLineDeterministic(t *testing.T) {
	for _, seed := range []int64{0, 1, -1, 42, 1 << 40, -(1 << 40), 9223372036854775807} {
		first := ShameLine(seed)
		for i := 0; i < 100; i++ {
			got := ShameLine(seed)
			if got != first {
				t.Fatalf("seed %d not deterministic: call %d = %+v, first = %+v", seed, i, got, first)
			}
		}
	}
}

// TestShameLineInPool verifies every returned Text and ColorHint comes from the
// declared pools — the selector can never fabricate content or index out of
// range for any seed.
func TestShameLineInPool(t *testing.T) {
	lineSet := map[string]bool{}
	for _, l := range ShameLines() {
		lineSet[l] = true
	}
	colorSet := map[string]bool{}
	for _, c := range ShameColors() {
		colorSet[c] = true
	}

	// Sweep a wide seed range including negatives and extremes.
	seeds := []int64{0, 1, -1, 2, 3, 100, -100, 12345, -12345, 1 << 62, -(1 << 62)}
	for i := int64(0); i < 500; i++ {
		seeds = append(seeds, i)
	}
	for _, seed := range seeds {
		s := ShameLine(seed)
		if !lineSet[s.Text] {
			t.Fatalf("seed %d: Text %q not in pool", seed, s.Text)
		}
		if !colorSet[s.ColorHint] {
			t.Fatalf("seed %d: ColorHint %q not in pool", seed, s.ColorHint)
		}
	}
}

// TestShameLineVariety confirms different seeds actually explore the pools:
// sweeping many seeds should hit every line and every color at least once.
// This guards against a broken selector that collapses to one entry.
func TestShameLineVariety(t *testing.T) {
	seenLine := map[string]bool{}
	seenColor := map[string]bool{}
	for seed := int64(0); seed < 2000; seed++ {
		s := ShameLine(seed)
		seenLine[s.Text] = true
		seenColor[s.ColorHint] = true
	}
	if len(seenLine) != len(ShameLines()) {
		t.Errorf("expected all %d lines exercised, saw %d", len(ShameLines()), len(seenLine))
	}
	if len(seenColor) != len(ShameColors()) {
		t.Errorf("expected all %d colors exercised, saw %d", len(ShameColors()), len(seenColor))
	}
}

// TestShamePoolsWellFormed checks the content invariants: a healthy count of
// lines, no blanks/dupes, and every color a 7-char #RRGGBB hex.
func TestShamePoolsWellFormed(t *testing.T) {
	lines := ShameLines()
	if len(lines) < 14 {
		t.Errorf("want at least 14 shame lines, got %d", len(lines))
	}
	seen := map[string]bool{}
	for i, l := range lines {
		if strings.TrimSpace(l) == "" {
			t.Errorf("line %d is blank", i)
		}
		if seen[l] {
			t.Errorf("duplicate line: %q", l)
		}
		seen[l] = true
	}

	for i, c := range ShameColors() {
		if len(c) != 7 || c[0] != '#' {
			t.Errorf("color %d %q is not a #RRGGBB hex", i, c)
		}
		for _, r := range c[1:] {
			isHex := (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
			if !isHex {
				t.Errorf("color %d %q has non-hex digit %q", i, c, r)
			}
		}
	}
}

// TestShameAccessorsAreCopies ensures the exported accessors hand out copies,
// so a caller mutating the returned slice cannot corrupt the package pools.
func TestShameAccessorsAreCopies(t *testing.T) {
	lines := ShameLines()
	if len(lines) > 0 {
		lines[0] = "MUTATED"
	}
	if ShameLines()[0] == "MUTATED" {
		t.Error("ShameLines() leaked its backing array; caller mutation corrupted the pool")
	}
	colors := ShameColors()
	if len(colors) > 0 {
		colors[0] = "MUTATED"
	}
	if ShameColors()[0] == "MUTATED" {
		t.Error("ShameColors() leaked its backing array; caller mutation corrupted the pool")
	}
}

// TestShameString checks the log-safe stringer includes the text and color.
func TestShameString(t *testing.T) {
	s := Shame{Text: "hi", ColorHint: "#FF5F87"}
	got := s.String()
	if !strings.Contains(got, "hi") || !strings.Contains(got, "#FF5F87") {
		t.Errorf("String() = %q, want it to contain text and color", got)
	}
}
