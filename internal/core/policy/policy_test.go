package policy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tokenomics/internal/core/snapshot"
)

// sampleSnapshot builds a deterministic snapshot with a small catalog whose
// presence flags drive the compliance verdicts under test.
func sampleSnapshot() snapshot.Snapshot {
	return snapshot.Snapshot{
		System: snapshot.SystemInfo{
			OS: "darwin", Arch: "arm64", Hostname: "host-1", ToolVersion: "9.9.9",
		},
		Rating: snapshot.Rating{Score: 72, Grade: "C", TokenomicsMultiplier: 3.5},
		Windows: snapshot.UsageWindows{
			Total: snapshot.WindowSummary{Tokens: snapshot.TokenTotals{TotalTokens: 1_000_000}},
		},
		Savings: snapshot.Savings{TotalUSD: 42.5, PlanSubsidyMultiplier: 0.8},
		Catalog: []snapshot.CatalogEntry{
			{ID: "cship", Title: "cship statusline", Category: "skill", Present: true},
			{ID: "ponytail", Title: "ponytail", Category: "skill", Present: false},
			{ID: "caveman", Title: "caveman", Category: "skill", Present: false},
			{ID: "plan-arbitrage", Title: "Plan arbitrage", Category: "method", Present: true},
		},
	}
}

func TestParse_Valid(t *testing.T) {
	src := []byte(`version: 1
organization: Acme
tools:
  - id: cship
  - id: ponytail
    desired: true
  - id: caveman
    desired: false
    note: opted out
`)
	p, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if p.Version != 1 || p.Organization != "Acme" || len(p.Tools) != 3 {
		t.Fatalf("unexpected policy: %+v", p)
	}
	if !p.Tools[0].Wanted() { // desired omitted → true
		t.Errorf("cship should default desired=true")
	}
	if !p.Tools[1].Wanted() {
		t.Errorf("ponytail explicit desired=true")
	}
	if p.Tools[2].Wanted() {
		t.Errorf("caveman explicit desired=false")
	}
	if p.Tools[2].Note != "opted out" {
		t.Errorf("note not parsed: %q", p.Tools[2].Note)
	}
}

func TestParse_VersionOmittedOK(t *testing.T) {
	p, err := Parse([]byte("tools:\n  - id: cship\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if p.Version != 0 {
		t.Errorf("version should stay 0 (omitted); got %d", p.Version)
	}
}

func TestParse_Errors(t *testing.T) {
	cases := map[string]string{
		"malformed yaml":      "tools:\n  - id: [broken\n",
		"unsupported version": "version: 99\ntools:\n  - id: cship\n",
		"no tools":            "version: 1\ntools: []\n",
		"empty id":            "version: 1\ntools:\n  - id: \"\"\n",
		"duplicate id":        "version: 1\ntools:\n  - id: cship\n  - id: cship\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(src)); err == nil {
				t.Fatalf("expected error for %s, got nil", name)
			}
		})
	}
}

func TestLoad_MissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope.yml")); err == nil {
		t.Fatal("expected error loading a missing file")
	}
}

func TestResolve(t *testing.T) {
	// Explicit path is returned verbatim (even if it does not exist — Load reports
	// that later as a non-zero error).
	got, err := Resolve("/some/explicit/path.yml")
	if err != nil || got != "/some/explicit/path.yml" {
		t.Fatalf("Resolve(explicit) = %q, %v", got, err)
	}

	// With no flag and no file present anywhere, Resolve errors.
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Chdir(dir) // cwd has no tokenomic_choices.yml
	if _, err := Resolve(""); err == nil {
		t.Fatal("expected error when no policy file exists")
	}

	// Drop the file in cwd → Resolve finds it (most-specific first).
	cwdFile := filepath.Join(dir, PolicyFileName)
	if err := os.WriteFile(cwdFile, []byte("tools:\n  - id: cship\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = Resolve("")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got != PolicyFileName && got != cwdFile {
		t.Fatalf("Resolve found %q, want the cwd file", got)
	}
}

func TestBuildCentralReport_Compliance(t *testing.T) {
	falsePtr := false
	pol := Policy{
		Version:      1,
		Organization: "Acme",
		Tools: []ToolPolicy{
			{ID: "cship"},                       // desired(default), present → compliant
			{ID: "ponytail"},                    // desired, absent → non-compliant + missing
			{ID: "caveman", Desired: &falsePtr}, // not desired, absent → compliant
			{ID: "plan-arbitrage"},              // desired, present (method) → compliant
			{ID: "ghost-tool"},                  // unknown id → known:false, non-compliant
		},
	}
	now := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)
	r := BuildCentralReport(pol, "/etc/tokenomic_choices.yml", sampleSnapshot(), now)

	if r.SchemaVersion != CentralReportSchemaVersion {
		t.Errorf("schema = %q", r.SchemaVersion)
	}
	if !r.GeneratedAt.Equal(now) {
		t.Errorf("generated_at = %v", r.GeneratedAt)
	}
	if r.Policy.Source != "/etc/tokenomic_choices.yml" || r.Policy.Organization != "Acme" || r.Policy.ToolCount != 5 {
		t.Errorf("policy meta = %+v", r.Policy)
	}
	if r.Host.Hostname != "host-1" || r.Host.OS != "darwin" || r.Host.ToolVersion != "9.9.9" {
		t.Errorf("host = %+v", r.Host)
	}

	byID := map[string]ToolCompliance{}
	for _, tc := range r.Tools {
		byID[tc.ID] = tc
	}
	want := []struct {
		id                                 string
		desired, present, compliant, known bool
	}{
		{"cship", true, true, true, true},
		{"ponytail", true, false, false, true},
		{"caveman", false, false, true, true},
		{"plan-arbitrage", true, true, true, true},
		{"ghost-tool", true, false, false, false},
	}
	for _, w := range want {
		got := byID[w.id]
		if got.Desired != w.desired || got.Present != w.present || got.Compliant != w.compliant || got.Known != w.known {
			t.Errorf("%s: got desired=%v present=%v compliant=%v known=%v; want %+v",
				w.id, got.Desired, got.Present, got.Compliant, got.Known, w)
		}
	}
	// Title/category are populated only for known tools.
	if byID["cship"].Title != "cship statusline" || byID["cship"].Category != "skill" {
		t.Errorf("cship title/category not projected: %+v", byID["cship"])
	}
	if byID["ghost-tool"].Title != "" {
		t.Errorf("unknown tool should have empty title")
	}

	s := r.Summary
	if s.Total != 5 || s.DesiredCount != 4 || s.PresentCount != 2 || s.CompliantCount != 3 || s.NonCompliant != 2 {
		t.Errorf("summary counts = %+v", s)
	}
	if s.FullyCompliant {
		t.Error("should not be fully compliant")
	}
	if len(s.Missing) != 2 || s.Missing[0] != "ghost-tool" || s.Missing[1] != "ponytail" {
		t.Errorf("missing (sorted) = %v", s.Missing)
	}
	if len(s.UnknownToolIDs) != 1 || s.UnknownToolIDs[0] != "ghost-tool" {
		t.Errorf("unknown ids = %v", s.UnknownToolIDs)
	}

	// Headline economics come straight from the snapshot (never hardcoded).
	if r.Tokenomics.RatingScore != 72 || r.Tokenomics.RatingGrade != "C" ||
		r.Tokenomics.TotalTokens != 1_000_000 || r.Tokenomics.TotalSavingsUSD != 42.5 {
		t.Errorf("tokenomics brief = %+v", r.Tokenomics)
	}

	// The report builder never uploads itself (device push is the real uploader);
	// status is honestly "reporting-only", not the stale "deferred" (B7).
	if r.Upload.Enabled || r.Upload.Status != "reporting-only" || r.Upload.Note == "" {
		t.Errorf("upload stub = %+v", r.Upload)
	}
}

func TestBuildCentralReport_FullyCompliant(t *testing.T) {
	pol := Policy{Tools: []ToolPolicy{{ID: "cship"}, {ID: "plan-arbitrage"}}}
	r := BuildCentralReport(pol, "p", sampleSnapshot(), time.Now())
	if !r.Summary.FullyCompliant {
		t.Errorf("expected fully compliant; summary=%+v", r.Summary)
	}
	if len(r.Summary.Missing) != 0 {
		t.Errorf("expected no missing; got %v", r.Summary.Missing)
	}
}

func TestBuildCentralReport_NormalizesOmittedVersion(t *testing.T) {
	pol := Policy{Version: 0, Tools: []ToolPolicy{{ID: "cship"}}}
	r := BuildCentralReport(pol, "p", sampleSnapshot(), time.Now())
	if r.Policy.Version != defaultPolicyVersion {
		t.Errorf("omitted version should normalize to %d; got %d", defaultPolicyVersion, r.Policy.Version)
	}
}

func TestCentralReport_JSONDeterministicAndValid(t *testing.T) {
	pol := Policy{Version: 1, Tools: []ToolPolicy{{ID: "cship"}, {ID: "ponytail"}}}
	now := time.Date(2026, 7, 2, 0, 0, 0, 0, time.UTC)
	r := BuildCentralReport(pol, "p", sampleSnapshot(), now)

	a, err := r.JSON()
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	b, _ := r.JSON()
	if string(a) != string(b) {
		t.Error("JSON encoding is not deterministic across calls")
	}
	var back map[string]any
	if err := json.Unmarshal(a, &back); err != nil {
		t.Fatalf("emitted JSON does not parse: %v", err)
	}
	for _, k := range []string{"schema_version", "host", "policy", "tools", "summary", "tokenomics", "upload"} {
		if _, ok := back[k]; !ok {
			t.Errorf("central report JSON missing key %q", k)
		}
	}
}

// TestCentralReport_EmptySlicesAreArrays guards that the summary list fields
// serialize as JSON arrays ([]) even when empty — never null — matching the
// documented central-report schema so a strict array-consuming collector does
// not choke. A fully-compliant policy leaves both `missing` and
// `unknown_tool_ids` empty.
func TestCentralReport_EmptySlicesAreArrays(t *testing.T) {
	pol := Policy{Tools: []ToolPolicy{{ID: "cship"}, {ID: "plan-arbitrage"}}}
	r := BuildCentralReport(pol, "p", sampleSnapshot(), time.Now())
	data, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var back struct {
		Summary struct {
			Missing        *[]string `json:"missing"`
			UnknownToolIDs *[]string `json:"unknown_tool_ids"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.Summary.Missing == nil {
		t.Error("summary.missing serialized as null; want []")
	}
	if back.Summary.UnknownToolIDs == nil {
		t.Error("summary.unknown_tool_ids serialized as null; want []")
	}
}

// TestCentralReport_NoSecretKeys is a guard that the report contract carries no
// credential-shaped field. It marshals a report and checks every (nested) JSON
// key against a denylist of secret-shaped names (AGENTS.md hard rule #6).
func TestCentralReport_NoSecretKeys(t *testing.T) {
	pol := Policy{Tools: []ToolPolicy{{ID: "cship"}}}
	r := BuildCentralReport(pol, "p", sampleSnapshot(), time.Now())
	data, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	deny := []string{"secret", "password", "token", "api_key", "apikey", "credential", "bearer", "authorization"}
	var walk func(any)
	walk = func(n any) {
		switch t2 := n.(type) {
		case map[string]any:
			for k, val := range t2 {
				lk := k
				for _, bad := range deny {
					if lk == bad {
						t.Errorf("central report exposes secret-shaped key %q", k)
					}
				}
				walk(val)
			}
		case []any:
			for _, e := range t2 {
				walk(e)
			}
		}
	}
	walk(v)
}
