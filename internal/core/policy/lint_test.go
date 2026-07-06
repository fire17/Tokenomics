package policy

import "testing"

// hasErrorCode reports whether diags contains an error-severity diagnostic with
// the given Code.
func hasErrorCode(diags []Diagnostic, code string) bool {
	for _, d := range diags {
		if d.IsError() && d.Code == code {
			return true
		}
	}
	return false
}

// hasWarnCode reports whether diags contains a warning-severity diagnostic with
// the given Code (optionally scoped to a tool id; "" matches any).
func hasWarnCode(diags []Diagnostic, code, toolID string) bool {
	for _, d := range diags {
		if d.Severity == SeverityWarning && d.Code == code && (toolID == "" || d.ToolID == toolID) {
			return true
		}
	}
	return false
}

var lintCatalog = []string{"cship", "ponytail", "caveman", "plan-arbitrage", "auto-compaction"}

// VAL-POLICY-010: Lint returns an error-severity Diagnostic when one tool id is
// declared both required and forbidden.
func TestLint_RequiredAndForbiddenCollision(t *testing.T) {
	p := Policy{
		Version: 2,
		Tools: []ToolPolicy{
			{ID: "cship", State: StateRequired},
			{ID: "cship", State: StateForbidden},
		},
	}
	diags := Lint(p, lintCatalog)
	if !hasErrorCode(diags, "required-and-forbidden") {
		t.Fatalf("expected a required-and-forbidden error; got %+v", diags)
	}
	if !HasError(diags) {
		t.Error("HasError should be true")
	}
}

// VAL-POLICY-011: Lint returns a WARNING (not an error) for a tool id that does
// not resolve against the catalog when at least one other id does resolve.
func TestLint_UnknownIDIsWarningWhenOthersResolve(t *testing.T) {
	p := Policy{
		Version: 2,
		Tools: []ToolPolicy{
			{ID: "cship"},          // known
			{ID: "ghost-tool-xyz"}, // unknown
		},
	}
	diags := Lint(p, lintCatalog)
	if !hasWarnCode(diags, "unknown-id", "ghost-tool-xyz") {
		t.Fatalf("expected a warning for the unknown id; got %+v", diags)
	}
	if HasError(diags) {
		t.Errorf("a single unknown id (with a resolving id present) must NOT be an error; got %+v", diags)
	}
}

// VAL-POLICY-012: Lint returns an ERROR when NO tool id resolves against the
// catalog (every id unknown).
func TestLint_NoIDResolvesIsError(t *testing.T) {
	p := Policy{
		Version: 2,
		Tools: []ToolPolicy{
			{ID: "ghost-one"},
			{ID: "ghost-two"},
		},
	}
	diags := Lint(p, lintCatalog)
	if !hasErrorCode(diags, "no-catalog-match") {
		t.Fatalf("expected a no-catalog-match error when every id is unknown; got %+v", diags)
	}
}

// VAL-POLICY-013: Lint returns an error-severity Diagnostic when a tool id
// appears more than once in tools:.
func TestLint_DuplicateIDIsError(t *testing.T) {
	p := Policy{
		Version: 2,
		Tools: []ToolPolicy{
			{ID: "cship"},
			{ID: "cship"},
		},
	}
	diags := Lint(p, lintCatalog)
	if !hasErrorCode(diags, "duplicate-id") {
		t.Fatalf("expected a duplicate-id error; got %+v", diags)
	}
}

// A fully-valid v2 policy produces no error diagnostics (the `policy lint`
// exit-0 path) — guards that the checks are not over-eager.
func TestLint_ValidPolicyHasNoErrors(t *testing.T) {
	p := Policy{
		Version: 2,
		Rev:     "2026-07-02T1",
		Tools: []ToolPolicy{
			{ID: "cship", State: StateRequired},
			{ID: "plan-arbitrage", State: StateOptional},
		},
		Sensitivity: &SensitivityPolicy{
			DefaultSensitive:  true,
			NonSensitiveRepos: []string{"github.com/acme/oss-*"},
		},
	}
	diags := Lint(p, lintCatalog)
	if HasError(diags) {
		t.Fatalf("valid policy should have no error diagnostics; got %+v", diags)
	}
}

// VAL-POLICY-015: an invalid glob in the sensitivity whitelist is a WARNING
// (surfaced, non-fatal) — a broken whitelist entry only ever makes the
// fail-closed classifier MORE sensitive, so it does not fail the schema.
func TestLint_InvalidGlobIsWarning(t *testing.T) {
	p := Policy{
		Version: 2,
		Tools:   []ToolPolicy{{ID: "cship"}},
		Sensitivity: &SensitivityPolicy{
			NonSensitiveRepos: []string{"a[b"}, // unterminated character class
		},
	}
	diags := Lint(p, lintCatalog)
	if !hasWarnCode(diags, "invalid-glob", "") {
		t.Fatalf("expected an invalid-glob warning; got %+v", diags)
	}
	if HasError(diags) {
		t.Errorf("a malformed sensitivity glob must NOT be error-severity; got %+v", diags)
	}
}

// VAL-POLICY-014: Lint returns a WARNING when a `locks` entry names an id that
// is absent from the `tools:` array (an orphan lock).
func TestLint_OrphanLockIsWarning(t *testing.T) {
	p := Policy{
		Version: 2,
		Tools:   []ToolPolicy{{ID: "cship", State: StateRequired}},
		Locks:   []string{"cship", "not-a-declared-tool"}, // second is an orphan
	}
	diags := Lint(p, lintCatalog)
	if !hasWarnCode(diags, "lock-absent", "not-a-declared-tool") {
		t.Fatalf("expected a lock-absent warning for the orphan lock; got %+v", diags)
	}
	// A lock that IS declared produces no lock-absent finding.
	if hasWarnCode(diags, "lock-absent", "cship") {
		t.Errorf("a declared lock must not warn; got %+v", diags)
	}
	// The orphan lock alone is a warning, not schema-fatal.
	if HasError(diags) {
		t.Errorf("an orphan lock must NOT be error-severity; got %+v", diags)
	}
}

// An invalid explicit state is an error; a locked id absent from tools: warns.
func TestLint_InvalidStateAndLockAbsent(t *testing.T) {
	p := Policy{
		Version: 2,
		Tools:   []ToolPolicy{{ID: "cship", State: State("bogus")}},
		Locks:   []string{"not-declared"},
	}
	diags := Lint(p, lintCatalog)
	if !hasErrorCode(diags, "invalid-state") {
		t.Errorf("expected an invalid-state error; got %+v", diags)
	}
	if !hasWarnCode(diags, "lock-absent", "not-declared") {
		t.Errorf("expected a lock-absent warning; got %+v", diags)
	}
}
