package policy

import (
	"encoding/json"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

// boolPtr is a tiny helper for the *bool Desired field.
func boolPtr(b bool) *bool { return &b }

// VAL-POLICY-001: a `version: 2` tokenomic_choices.yml parses into the extended
// policy.Policy / policy.ToolPolicy structs — per-entry state/pin/note plus
// top-level rev/locks/sensitivity — using the exact DESIGN §3.1 YAML keys.
func TestParse_V2_ExtendedSchema(t *testing.T) {
	src := []byte(`version: 2
organization: Acme
rev: "2026-07-02T1"
tools:
  - id: cship
    state: required
    pin: "abc123"
    note: statusline
  - id: caveman
    state: forbidden
  - id: ponytail
    desired: false
locks: [auto-compaction]
sensitivity:
  default_sensitive: true
  non_sensitive_repos: ["github.com/acme/oss-*"]
  required_auth_for_sensitive: ["api", "enterprise"]
`)
	got, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse v2: %v", err)
	}

	want := Policy{
		Version:      2,
		Organization: "Acme",
		Rev:          "2026-07-02T1",
		Tools: []ToolPolicy{
			{ID: "cship", State: StateRequired, Pin: "abc123", Note: "statusline"},
			{ID: "caveman", State: StateForbidden},
			{ID: "ponytail", Desired: boolPtr(false)},
		},
		Locks: []string{"auto-compaction"},
		Sensitivity: &SensitivityPolicy{
			DefaultSensitive:         true,
			NonSensitiveRepos:        []string{"github.com/acme/oss-*"},
			RequiredAuthForSensitive: []string{"api", "enterprise"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parsed v2 policy mismatch:\n got=%+v\nwant=%+v", got, want)
	}

	// Field-by-field assertions per the contract's explicit list.
	if got.Version != 2 {
		t.Errorf("Version = %d, want 2", got.Version)
	}
	if got.Tools[0].State != StateRequired || got.Tools[0].Pin != "abc123" || got.Tools[0].Note != "statusline" {
		t.Errorf("Tools[0] = %+v", got.Tools[0])
	}
	if got.Rev != "2026-07-02T1" {
		t.Errorf("Rev = %q", got.Rev)
	}
	if len(got.Locks) != 1 || got.Locks[0] != "auto-compaction" {
		t.Errorf("Locks = %v", got.Locks)
	}
	if got.Sensitivity == nil || !got.Sensitivity.DefaultSensitive ||
		len(got.Sensitivity.RequiredAuthForSensitive) != 2 {
		t.Errorf("Sensitivity = %+v", got.Sensitivity)
	}
}

// VAL-POLICY-002: ToolPolicy.Resolved() migration truth table (DESIGN §3.1) —
// explicit State wins; else Desired true→required / false→optional; else
// (both absent) required.
func TestToolPolicy_Resolved_TruthTable(t *testing.T) {
	cases := []struct {
		name string
		tp   ToolPolicy
		want State
	}{
		{"state required wins", ToolPolicy{State: StateRequired}, StateRequired},
		{"state forbidden wins", ToolPolicy{State: StateForbidden}, StateForbidden},
		{"state optional wins", ToolPolicy{State: StateOptional}, StateOptional},
		{"state wins over desired", ToolPolicy{State: StateForbidden, Desired: boolPtr(true)}, StateForbidden},
		{"desired true → required", ToolPolicy{Desired: boolPtr(true)}, StateRequired},
		{"desired false → optional", ToolPolicy{Desired: boolPtr(false)}, StateOptional},
		{"both absent → required", ToolPolicy{}, StateRequired},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.tp.Resolved(); got != c.want {
				t.Errorf("Resolved() = %q, want %q", got, c.want)
			}
		})
	}
}

// VAL-POLICY-003: Policy.Normalize() canonicalizes a v1 policy to v2 — every
// tool's State equals Resolved() and Desired is cleared to nil.
func TestPolicy_Normalize_V1toV2(t *testing.T) {
	p := Policy{
		Version: 1,
		Tools: []ToolPolicy{
			{ID: "cship"},                            // desired-omitted → required
			{ID: "ponytail", Desired: boolPtr(true)}, // → required
			{ID: "caveman", Desired: boolPtr(false)}, // → optional
		},
	}
	n := p.Normalize()

	wantStates := map[string]State{"cship": StateRequired, "ponytail": StateRequired, "caveman": StateOptional}
	for _, tool := range n.Tools {
		if tool.Desired != nil {
			t.Errorf("%s: Desired not cleared: %v", tool.ID, *tool.Desired)
		}
		if tool.State != wantStates[tool.ID] {
			t.Errorf("%s: State = %q, want %q", tool.ID, tool.State, wantStates[tool.ID])
		}
		if tool.State != tool.Resolved() {
			t.Errorf("%s: State %q != Resolved() %q", tool.ID, tool.State, tool.Resolved())
		}
	}

	// Purity: the original policy is not mutated by Normalize.
	if p.Tools[0].State != "" || p.Tools[2].Desired == nil {
		t.Error("Normalize mutated the receiver")
	}
}

// VAL-POLICY-004: an omitted top-level version normalizes to 1
// (defaultPolicyVersion) — a version-less file is read as v1 and resolves via
// `desired:`, preserving shipped behavior.
func TestPolicy_OmittedVersion_NormalizesToV1(t *testing.T) {
	p, err := Parse([]byte("tools:\n  - id: cship\n  - id: caveman\n    desired: false\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	n := p.Normalize()
	if n.Version != 1 {
		t.Errorf("normalized Version = %d, want 1 (defaultPolicyVersion)", n.Version)
	}
	// Desired-based resolution: desired-omitted → required, desired:false → optional.
	if n.Tools[0].State != StateRequired {
		t.Errorf("cship (desired omitted) → %q, want required", n.Tools[0].State)
	}
	if n.Tools[1].State != StateOptional {
		t.Errorf("caveman (desired:false) → %q, want optional", n.Tools[1].State)
	}
}

// VAL-POLICY-005: Validate accepts version ∈ {1,2} and rejects other concrete
// values (e.g. 3), via isSupportedPolicyVersion.
func TestPolicy_Validate_VersionSet(t *testing.T) {
	mk := func(v int) Policy { return Policy{Version: v, Tools: []ToolPolicy{{ID: "cship"}}} }
	if err := mk(1).Validate(); err != nil {
		t.Errorf("version 1 should validate: %v", err)
	}
	if err := mk(2).Validate(); err != nil {
		t.Errorf("version 2 should validate: %v", err)
	}
	if err := mk(3).Validate(); err == nil {
		t.Error("version 3 should be rejected")
	}
	if !isSupportedPolicyVersion(1) || !isSupportedPolicyVersion(2) || isSupportedPolicyVersion(3) {
		t.Error("isSupportedPolicyVersion should accept {1,2} and reject 3")
	}
}

// VAL-POLICY-006: the shipped KnownFields(false) decoder path forward-tolerates
// a v2 file — the unknown state/pin/sensitivity keys do not error and the
// tools: list is still read (P20 forward-degrade). We assert this against the
// exact decoder configuration Parse uses (yaml.v3 Node.Decode, no KnownFields).
func TestParse_V1Reader_ForwardToleratesV2(t *testing.T) {
	v2 := []byte(`version: 2
tools:
  - id: cship
    state: required
    pin: "x"
sensitivity:
  default_sensitive: true
  non_sensitive_repos: ["a/*"]
`)
	// Decode into a v1-shaped struct (no State/Pin/Sensitivity fields) through
	// the same tolerant decoder Parse uses — extra keys must be ignored.
	type toolV1 struct {
		ID      string `yaml:"id"`
		Desired *bool  `yaml:"desired"`
	}
	type policyV1 struct {
		Version int      `yaml:"version"`
		Tools   []toolV1 `yaml:"tools"`
	}
	var pv1 policyV1
	if err := yaml.Unmarshal(v2, &pv1); err != nil {
		t.Fatalf("v1-tolerant decode of v2 bytes errored: %v", err)
	}
	if len(pv1.Tools) == 0 {
		t.Fatalf("v1 reader did not read the tools: list from a v2 file")
	}

	// And the shipped Parse itself accepts the v2 file and reads the tools list.
	p, err := Parse(v2)
	if err != nil {
		t.Fatalf("Parse of v2 file errored: %v", err)
	}
	if len(p.Tools) == 0 {
		t.Fatal("Parse read an empty Tools slice from a v2 file")
	}
}

// VAL-POLICY-007: SensitivityPolicy marshals/unmarshals with exactly the RES-4
// wire keys default_sensitive / non_sensitive_repos / required_auth_for_sensitive
// in BOTH YAML and JSON.
func TestSensitivityPolicy_WireKeys_RoundTrip(t *testing.T) {
	s := SensitivityPolicy{
		DefaultSensitive:         true,
		NonSensitiveRepos:        []string{"github.com/acme/oss-*"},
		RequiredAuthForSensitive: []string{"api", "enterprise"},
	}

	// JSON keys.
	jb, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var jm map[string]any
	if err := json.Unmarshal(jb, &jm); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"default_sensitive", "non_sensitive_repos", "required_auth_for_sensitive"} {
		if _, ok := jm[k]; !ok {
			t.Errorf("JSON missing wire key %q (got %s)", k, jb)
		}
	}
	var jback SensitivityPolicy
	if err := json.Unmarshal(jb, &jback); err != nil || !reflect.DeepEqual(jback, s) {
		t.Errorf("JSON round-trip mismatch: %+v err=%v", jback, err)
	}

	// YAML keys.
	yb, err := yaml.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var ym map[string]any
	if err := yaml.Unmarshal(yb, &ym); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"default_sensitive", "non_sensitive_repos", "required_auth_for_sensitive"} {
		if _, ok := ym[k]; !ok {
			t.Errorf("YAML missing wire key %q (got %s)", k, yb)
		}
	}
	var yback SensitivityPolicy
	if err := yaml.Unmarshal(yb, &yback); err != nil || !reflect.DeepEqual(yback, s) {
		t.Errorf("YAML round-trip mismatch: %+v err=%v", yback, err)
	}
}

// VAL-POLICY-008: SensitivityPolicy.Classify is fail-closed — a remote matching
// a non_sensitive_repos glob → non-sensitive (false); no match, or empty/nil
// remotes → DefaultSensitive.
func TestSensitivityPolicy_Classify_FailClosed(t *testing.T) {
	sens := SensitivityPolicy{
		DefaultSensitive:  true,
		NonSensitiveRepos: []string{"github.com/acme/oss-*"},
	}
	cases := []struct {
		name    string
		sens    SensitivityPolicy
		remotes []string
		want    bool
	}{
		{"empty remotes → DefaultSensitive(true)", sens, nil, true},
		{"empty slice → DefaultSensitive(true)", sens, []string{}, true},
		{"https match → non-sensitive", sens, []string{"https://github.com/acme/oss-foo.git"}, false},
		{"scp match → non-sensitive", sens, []string{"git@github.com:acme/oss-bar.git"}, false},
		{"no match → DefaultSensitive(true)", sens, []string{"https://github.com/acme/secret.git"}, true},
		{
			"default false, no match → non-sensitive",
			SensitivityPolicy{DefaultSensitive: false},
			[]string{"https://x/y.git"},
			false,
		},
		{
			"one of many matches → non-sensitive", sens,
			[]string{"https://github.com/acme/secret.git", "git@github.com:acme/oss-baz.git"},
			false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.sens.Classify(c.remotes); got != c.want {
				t.Errorf("Classify(%v) = %v, want %v", c.remotes, got, c.want)
			}
		})
	}
}
