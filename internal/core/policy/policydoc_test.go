package policy

import (
	"encoding/json"
	"testing"
)

// v2DocFixture is the canonical v2 policy the SPA editor round-trips.
func v2DocFixture() Policy {
	f := false
	return Policy{
		Version:      2,
		Organization: "Acme",
		Rev:          "2026-07-02T1",
		Tools: []ToolPolicy{
			{ID: "cship", State: StateRequired, Pin: "abc123", Note: "statusline"},
			{ID: "caveman", State: StateForbidden},
			{ID: "ponytail", Desired: &f}, // migrates to optional in the projection
		},
		Locks: []string{"auto-compaction"},
		Sensitivity: &SensitivityPolicy{
			DefaultSensitive:         true,
			NonSensitiveRepos:        []string{"github.com/acme/oss-*"},
			RequiredAuthForSensitive: []string{"api", "enterprise"},
		},
	}
}

// TestPolicyDoc_Projection_Golden freezes the SPA editor projection of a v2
// policy and asserts it is the CANONICAL v2 form: every tool carries an explicit
// `state` (the v1 desired:false ponytail migrates to `optional`), and the
// sensitivity block uses exactly the RES-4 keys (VAL-CONFIG-017 support).
func TestPolicyDoc_Projection_Golden(t *testing.T) {
	doc := NewPolicyDoc(v2DocFixture())
	got, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "policy_doc_v2.golden", got)

	var m map[string]any
	if err := json.Unmarshal(got, &m); err != nil {
		t.Fatal(err)
	}

	// Tools are canonical-v2: explicit state, ponytail migrated to optional.
	tools := m["tools"].([]any)
	if len(tools) != 3 {
		t.Fatalf("tools len = %d, want 3", len(tools))
	}
	byID := map[string]map[string]any{}
	for _, tv := range tools {
		tm := tv.(map[string]any)
		byID[tm["id"].(string)] = tm
	}
	if byID["cship"]["state"] != string(StateRequired) {
		t.Errorf("cship state = %v, want required", byID["cship"]["state"])
	}
	if byID["caveman"]["state"] != string(StateForbidden) {
		t.Errorf("caveman state = %v, want forbidden", byID["caveman"]["state"])
	}
	if byID["ponytail"]["state"] != string(StateOptional) {
		t.Errorf("ponytail (desired:false) should migrate to optional; got %v", byID["ponytail"]["state"])
	}
	// The legacy boolean must NOT leak into the projection.
	if _, bad := byID["ponytail"]["desired"]; bad {
		t.Errorf("PolicyDoc must not carry the legacy `desired` field")
	}
}

// VAL-CONFIG-017 (owner: admin-spa; supported here by the owner projection):
// PolicyDoc.sensitivity binds exactly default_sensitive / non_sensitive_repos /
// required_auth_for_sensitive — never non_sensitive_remotes.
func TestPolicyDoc_Sensitivity_RES4Keys(t *testing.T) {
	doc := NewPolicyDoc(v2DocFixture())
	got, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(got, &m); err != nil {
		t.Fatal(err)
	}
	sens, ok := m["sensitivity"].(map[string]any)
	if !ok {
		t.Fatalf("sensitivity block missing; got %T", m["sensitivity"])
	}
	want := []string{"default_sensitive", "non_sensitive_repos", "required_auth_for_sensitive"}
	for _, k := range want {
		if _, ok := sens[k]; !ok {
			t.Errorf("sensitivity missing RES-4 key %q", k)
		}
	}
	for k := range sens {
		if !contains(want, k) {
			t.Errorf("sensitivity has unexpected key %q (RES-4 shape is fixed)", k)
		}
	}
	if _, bad := sens["non_sensitive_remotes"]; bad {
		t.Errorf("sensitivity must NOT bind the pre-reconcile key `non_sensitive_remotes`")
	}

	// A fixture written with the OLD key must not populate the reconciled field:
	// decoding `non_sensitive_remotes` into SensitivityPolicy yields an empty
	// NonSensitiveRepos (the old shape is not accepted).
	var s SensitivityPolicy
	if err := json.Unmarshal([]byte(`{"non_sensitive_remotes":["x/*"]}`), &s); err != nil {
		t.Fatal(err)
	}
	if len(s.NonSensitiveRepos) != 0 {
		t.Errorf("the legacy non_sensitive_remotes key must not bind NonSensitiveRepos; got %v", s.NonSensitiveRepos)
	}
}
