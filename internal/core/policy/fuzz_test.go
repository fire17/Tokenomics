package policy

import (
	"testing"
)

// FuzzPolicyParse (VAL-FUZZ-006/007) holds the fuzz-invariant contract over the
// hostile-YAML policy parser: it never panics; it is byte- and alias-bounded for
// ANY input (RES-14 — the io.LimitReader byte cap + the checkAliasExpansion
// alias-bomb gate, both in policy.Parse); on success it yields a structurally
// valid Policy (Parse runs Validate); and it accepts unknown keys
// (forward-compat) rather than hard-failing on them.
func FuzzPolicyParse(f *testing.F) {
	seedPolicyCorpus(f)

	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := Parse(data) // must never panic; bounded in time+memory
		if err != nil {
			return // degraded input → honest error, no partial policy
		}
		// Success ⇒ structurally valid (re-assert the invariant Parse enforced).
		if verr := p.Validate(); verr != nil {
			t.Fatalf("Parse succeeded but the Policy is invalid: %v", verr)
		}
		// Normalize is a pure, total function on any valid policy.
		_ = p.Normalize()
	})
}

// seedPolicyCorpus adds valid, forward-compat, and hostile YAML seeds — including
// the billion-laughs alias bomb (reused from policy_bounds_test.go) so the
// bounded-parse invariant (VAL-FUZZ-007) is exercised on every fuzz run.
func seedPolicyCorpus(f *testing.F) {
	f.Helper()
	f.Add([]byte(``))
	f.Add([]byte("version: 2\ntools:\n  - id: cship\n    state: required\n"))
	f.Add([]byte("version: 1\ntools:\n  - id: cship\n"))
	// Forward-compat: unknown top-level + per-tool keys must NOT fail (VAL-FUZZ-006).
	f.Add([]byte("version: 1\nfuture_top_key: 7\ntools:\n  - id: cship\n    unknown_tool_key: x\n"))
	f.Add([]byte("tools:\n  - id: [broken\n")) // malformed
	f.Add([]byte("- - - - -\n"))               // hostile structure
	f.Add(buildAliasBomb())                    // alias bomb → must stay bounded
}

// TestPolicyParse_UnknownKeysForwardCompat is the deterministic proof for
// VAL-FUZZ-006: a document with unknown top-level and per-tool keys parses
// successfully (forward-compat) instead of erroring.
func TestPolicyParse_UnknownKeysForwardCompat(t *testing.T) {
	doc := []byte("version: 1\n" +
		"organization: acme\n" +
		"future_field: whatever\n" +
		"tools:\n" +
		"  - id: cship\n" +
		"    state: required\n" +
		"    unknown_tool_key: 9\n")
	p, err := Parse(doc)
	if err != nil {
		t.Fatalf("unknown keys must be accepted (forward-compat), got: %v", err)
	}
	if len(p.Tools) != 1 || p.Tools[0].ID != "cship" {
		t.Fatalf("known fields must still bind through unknown keys: %+v", p.Tools)
	}
}

// NOTE (VAL-FUZZ-007): the alias-bomb bounded-parse gate — a billion-laughs
// document refused within a per-call deadline under a MemStats-delta ceiling — is
// owned by TestPolicyParseAliasBomb (policy_bounds_test.go, RES-14/VAL-CORE-002).
// FuzzPolicyParse carries the same buildAliasBomb() input as a seed so the bound
// is exercised on every fuzz run; the deterministic ceiling assertion is not
// duplicated here (single source of truth, Principle 12).
