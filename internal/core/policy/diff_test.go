package policy

import (
	"encoding/json"
	"testing"
)

// TestDiff_GroupedAddedRemovedChanged proves policy.Diff emits a STRUCTURED,
// grouped-by-rec/section diff with added/removed/changed ops — the server-authored
// payload the SPA renders instead of a text diff (VAL-CONFIG-010). It exercises a
// tool added, a tool removed, a tool whose state changed, an unchanged tool (no
// entry), and a settings (organization) change.
func TestDiff_GroupedAddedRemovedChanged(t *testing.T) {
	base := Policy{
		Version:      2,
		Organization: "acme",
		Tools: []ToolPolicy{
			{ID: "plan-arbitrage", State: StateRequired},    // stays → no entry
			{ID: "codex-utilization", State: StateRequired}, // removed
			{ID: "nexus", State: StateOptional},             // changed → required
		},
	}
	desired := Policy{
		Version:      2,
		Organization: "acme-corp", // changed
		Tools: []ToolPolicy{
			{ID: "plan-arbitrage", State: StateRequired},
			{ID: "nexus", State: StateRequired},           // changed from optional
			{ID: "auto-compaction", State: StateRequired}, // added
		},
	}

	d := Diff(base, desired)

	// Two groups: recs then settings.
	if len(d.Groups) != 2 {
		t.Fatalf("groups = %d, want 2 (rec + section)", len(d.Groups))
	}
	rec := d.Groups[0]
	if rec.Kind != DiffKindRec {
		t.Fatalf("first group kind = %q, want %q", rec.Kind, DiffKindRec)
	}

	byID := map[string]PolicyDiffEntry{}
	for _, e := range rec.Entries {
		byID[e.ID] = e
	}
	if _, ok := byID["plan-arbitrage"]; ok {
		t.Fatalf("unchanged tool plan-arbitrage should produce no diff entry")
	}
	if e := byID["auto-compaction"]; e.Op != DiffOpAdded {
		t.Fatalf("auto-compaction op = %q, want added", e.Op)
	}
	if e := byID["codex-utilization"]; e.Op != DiffOpRemoved {
		t.Fatalf("codex-utilization op = %q, want removed", e.Op)
	}
	if e := byID["nexus"]; e.Op != DiffOpChanged || e.From != "optional" || e.To != "required" {
		t.Fatalf("nexus entry = %+v, want changed optional→required", e)
	}

	// Entries are sorted by id (deterministic output).
	for i := 1; i < len(rec.Entries); i++ {
		if rec.Entries[i-1].ID > rec.Entries[i].ID {
			t.Fatalf("rec entries not id-sorted: %q > %q", rec.Entries[i-1].ID, rec.Entries[i].ID)
		}
	}

	sec := d.Groups[1]
	if sec.Kind != DiffKindSection {
		t.Fatalf("second group kind = %q, want %q", sec.Kind, DiffKindSection)
	}
	var org PolicyDiffEntry
	for _, e := range sec.Entries {
		if e.ID == "organization" {
			org = e
		}
	}
	if org.Op != DiffOpChanged || org.From != "acme" || org.To != "acme-corp" {
		t.Fatalf("organization entry = %+v, want changed acme→acme-corp", org)
	}
}

// TestDiff_V1BaseNormalizesToV2 proves a v1 policy (desired-boolean) diffs
// coherently against a v2 policy: the v1 `desired:true` normalizes to `required`,
// so an identical rec across the two versions produces NO spurious change entry.
func TestDiff_V1BaseNormalizesToV2(t *testing.T) {
	yes := true
	v1 := Policy{Tools: []ToolPolicy{{ID: "plan-arbitrage", Desired: &yes}}}
	v2 := Policy{Version: 2, Tools: []ToolPolicy{{ID: "plan-arbitrage", State: StateRequired}}}
	d := Diff(v1, v2)
	if len(d.Groups) != 0 {
		b, _ := json.Marshal(d)
		t.Fatalf("v1 required vs v2 required should be a no-op diff, got %s", b)
	}
}

// TestDiff_GroupsAlwaysArray proves Groups marshals as [] (never null) so a strict
// array-consuming client never chokes (P20).
func TestDiff_GroupsAlwaysArray(t *testing.T) {
	same := Policy{Version: 2, Tools: []ToolPolicy{{ID: "nexus", State: StateRequired}}}
	b, err := json.Marshal(Diff(same, same))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(b); got != `{"groups":[]}` {
		t.Fatalf("empty diff = %s, want {\"groups\":[]}", got)
	}
}
