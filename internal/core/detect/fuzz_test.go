package detect

import (
	"strings"
	"testing"
)

// FuzzParseVersion (VAL-FUZZ-011) fuzzes the harness `--version` stranger-byte
// parser: ParseVersion is fed arbitrary CLI output and must never panic. Two
// invariants hold on every input:
//
//	(1) The result is always a substring of the input (regexp.FindString can only
//	    return a matched span), so no data is fabricated.
//	(2) A non-empty result is itself a well-formed version token — feeding it back
//	    through ParseVersion returns it unchanged (idempotent / self-consistent),
//	    which is what lets detection compare/version-gate on it safely.
//
// The seed corpus mirrors detect/harness_test.go's TestParseVersion table plus
// hostile shapes (huge digit runs, control bytes, invalid UTF-8, empty).
func FuzzParseVersion(f *testing.F) {
	seeds := []string{
		"2.1.197 (Claude Code)",
		"codex-cli 0.129.0-alpha.15",
		"claude 1.2",
		"v0.129.0-alpha.15\n",
		"no version here",
		"",
		"...",
		"9999999999999999999.0.0",
		strings.Repeat("1234567890.", 5000),
		"\x00\x01\x02 3.4.5 \xff\xfe",
		"version:\tnot-a-number-.-",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, out string) {
		got := ParseVersion(out) // must never panic
		if got == "" {
			return // no version-shaped token — an honest empty result
		}
		// (1) never fabricate: the result is a literal span of the input.
		if !strings.Contains(out, got) {
			t.Fatalf("ParseVersion(%q) = %q is not a substring of the input", out, got)
		}
		// (2) self-consistent: a returned token is a full, stable version token.
		if !versionRe.MatchString(got) {
			t.Fatalf("ParseVersion returned %q which does not match versionRe", got)
		}
		if again := ParseVersion(got); again != got {
			t.Fatalf("ParseVersion not idempotent: %q -> %q", got, again)
		}
	})
}
