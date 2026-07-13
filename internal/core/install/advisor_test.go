package install

import (
	"encoding/json"
	"strings"
	"testing"
)

// stubAdvisor is a fake CollisionAdvisor: the seam exists precisely so a plan can be
// advised without install importing collide (which imports install — a cycle).
type stubAdvisor []Advisory

func (s stubAdvisor) Advise(string) []Advisory { return []Advisory(s) }

func TestAdvise_NilAdvisorIsHonestSilence(t *testing.T) {
	p, err := PlanFor("semble")
	if err != nil {
		t.Fatal(err)
	}
	before := len(p.Warnings)
	p.Advise(nil) // no collision knowledge available
	if len(p.Warnings) != before || len(p.Collisions) != 0 {
		t.Fatal("a nil advisor fabricated collision output")
	}
}

// Advisories are ordered deterministically: live (Present) pairs first, then worst
// verdict, then by id — a plan must lead with what can bite today.
func TestAdvise_OrdersLiveAndSevereFirst(t *testing.T) {
	p, err := PlanFor("semble")
	if err != nil {
		t.Fatal(err)
	}
	p.Advise(stubAdvisor{
		{Other: "z-absent", Verdict: VerdictNeedsOrdering, Reason: "r"},
		{Other: "a-absent-bad", Verdict: VerdictIncompatible, Reason: "r"},
		{Other: "b-live", Verdict: VerdictNeedsOrdering, Reason: "r", Present: true},
	})
	got := []string{p.Collisions[0].Other, p.Collisions[1].Other, p.Collisions[2].Other}
	want := []string{"b-live", "a-absent-bad", "z-absent"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("advisory order = %v, want %v (live first, then severity, then id)", got, want)
		}
	}
}

// Every warning must say what to DO. needs-ordering is a SERIALIZATION requirement,
// never a refusal (the owner ruling): the pair coexists when installed sequentially.
func TestAdvise_WarningsAreActionableAndNotRefusals(t *testing.T) {
	p, _ := PlanFor("semble")
	p.Advise(stubAdvisor{
		{Other: "other-mcp", Verdict: VerdictNeedsOrdering, Reason: "both write mcpServers", Present: true},
		{Other: "rival", Verdict: VerdictIncompatible, Reason: "same entrypoint"},
	})
	joined := strings.Join(p.Warnings, "\n")
	if !strings.Contains(joined, "SEQUENTIALLY") || !strings.Contains(joined, "not refused") {
		t.Errorf("needs-ordering warning must prescribe serialization, not refusal:\n%s", joined)
	}
	if !strings.Contains(joined, "ALREADY INSTALLED on this machine") {
		t.Error("a live collision is not marked as live")
	}
	if !strings.Contains(joined, "INCOMPATIBLE") || !strings.Contains(joined, "do not install both") {
		t.Errorf("incompatible warning is not actionable:\n%s", joined)
	}
}

// The advisory is PROSE + structure layered ON a pure plan: it must never move the
// PlanHash, or a new catalog rec beside this one would silently revoke consent.
func TestAdvise_NeverMovesPlanHash(t *testing.T) {
	p, _ := PlanFor("semble")
	before := p.PlanHash
	p.Advise(stubAdvisor{{Other: "x", Verdict: VerdictIncompatible, Reason: "r", Present: true}})
	if p.PlanHash != before {
		t.Fatal("collision advisories moved the consent key")
	}
	// JSON stays additive: collisions omitted entirely when there are none.
	clean, _ := PlanFor("ponytail")
	b, err := json.Marshal(clean)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "collisions") {
		t.Error("an un-advised plan emitted a collisions key")
	}
}
