package policy

import (
	"encoding/json"
	"testing"
)

// VAL-POLICY-023: on a genuinely-v2 policy the report computes Tools[]/Summary
// via Verdict, so a forbidden-and-present tool is Compliant:false and
// Summary.FullyCompliant:false — the shipped v1-boolean shortcut
// (!desired || present) would have wrongly reported it compliant.
//
// Deterministic proof at the builder surface: sampleSnapshot() has cship present
// and plan-arbitrage present. A CLI golden cannot force a specific tool present
// on an arbitrary machine, so this fixes the presence via the injected snapshot
// (the same detection-driven seam the CLI feeds BuildCentralReport).
func TestBuildCentralReport_V2_ForbiddenPresent_NonCompliant(t *testing.T) {
	pol := Policy{
		Version: 2,
		Tools: []ToolPolicy{
			{ID: "cship", State: StateForbidden},         // present + forbidden → NON-compliant
			{ID: "plan-arbitrage", State: StateRequired}, // present + required → compliant
			{ID: "ponytail", State: StateOptional},       // absent + optional → compliant
		},
	}
	r := BuildCentralReport(pol, "/etc/tokenomic_choices.yml", sampleSnapshot(), fixedReportTime)

	byID := map[string]ToolCompliance{}
	for _, tc := range r.Tools {
		byID[tc.ID] = tc
	}

	cship := byID["cship"]
	if cship.Desired != false {
		t.Errorf("forbidden cship should be desired=false; got %v", cship.Desired)
	}
	if cship.Present != true {
		t.Fatalf("test premise broken: cship must be present in sampleSnapshot; got present=%v", cship.Present)
	}
	if cship.Compliant != false {
		t.Errorf("forbidden-and-present cship must be Compliant:false; got %+v", cship)
	}
	// The v1-boolean shortcut would have said compliant here — assert we escaped it.
	if v1Shortcut := (!cship.Desired || cship.Present); v1Shortcut != true {
		t.Fatalf("sanity: v1 shortcut premise")
	} // v1Shortcut==true (would-be-compliant) yet cship.Compliant is false ⇒ Verdict path.

	if r.Summary.FullyCompliant {
		t.Errorf("a forbidden-present tool must make Summary.FullyCompliant:false; got %+v", r.Summary)
	}
	if byID["plan-arbitrage"].Compliant != true {
		t.Errorf("required-and-present plan-arbitrage should be compliant; got %+v", byID["plan-arbitrage"])
	}
	if byID["ponytail"].Compliant != true {
		t.Errorf("optional ponytail should be compliant regardless of presence; got %+v", byID["ponytail"])
	}

	// Golden: freeze the v2 forbidden-present report bytes.
	got, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "central_report_v2_forbidden.golden", got)

	// The emitted JSON reflects the verdict too (belt-and-suspenders).
	var m map[string]any
	if err := json.Unmarshal(got, &m); err != nil {
		t.Fatal(err)
	}
	if m["summary"].(map[string]any)["fully_compliant"] != false {
		t.Errorf("summary.fully_compliant should be false in JSON")
	}
}
