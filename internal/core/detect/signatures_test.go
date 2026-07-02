package detect

import (
	"path/filepath"
	"testing"
)

// TOOL-001: each signature TYPE detects a present tool from injected state.

func TestSignature_Binary(t *testing.T) {
	srcs := stubSources()
	srcs.LookPath = func(name string) (string, bool) { return "/bin/" + name, name == "cship" }
	got := DetectTool(srcs, "cship", []Signature{{Kind: SigBinary, Param: "cship"}})
	if !got.Present || got.MatchedBy != SigBinary {
		t.Fatalf("binary signature not detected: %+v", got)
	}
}

func TestSignature_SkillDir(t *testing.T) {
	srcs := stubSources()
	srcs.Home = "/home/u"
	want := filepath.Join("/home/u", ".claude", "skills", "ponytail", "SKILL.md")
	srcs.FileExists = func(p string) bool { return p == want }
	got := DetectTool(srcs, "ponytail", SignaturesForID("ponytail"))
	if !got.Present || got.MatchedBy != SigSkillDir {
		t.Fatalf("fake skill dir not detected: %+v", got)
	}
}

func TestSignature_SkillDir_ProjectLocal(t *testing.T) {
	srcs := stubSources()
	srcs.Home = "/home/u"
	want := filepath.Join(".claude", "skills", "caveman", "SKILL.md")
	srcs.FileExists = func(p string) bool { return p == want } // project-local only
	got := DetectTool(srcs, "caveman", SignaturesForID("caveman"))
	if !got.Present {
		t.Fatalf("project-local skill dir not detected: %+v", got)
	}
}

func TestSignature_MCP(t *testing.T) {
	srcs := stubSources()
	srcs.Home = "/home/u"
	claudeJSON := filepath.Join("/home/u", ".claude.json")
	srcs.ReadFile = func(p string) ([]byte, error) {
		if p == claudeJSON {
			return []byte(`{"mcpServers":{"codebase-memory-mcp":{"command":"x"}}}`), nil
		}
		return nil, errNoFile
	}
	got := DetectTool(srcs, "codebase-memory-mcp", SignaturesForID("codebase-memory-mcp"))
	if !got.Present || got.MatchedBy != SigMCP {
		t.Fatalf("fake MCP entry not detected: %+v", got)
	}
}

func TestSignature_Semble_MCP(t *testing.T) {
	// Semble is detectable via its mcpServers entry (its primary uvx/pip MCP
	// install form), not only as a Claude skill dir — MCP fires first.
	srcs := stubSources()
	srcs.Home = "/home/u"
	claudeJSON := filepath.Join("/home/u", ".claude.json")
	srcs.ReadFile = func(p string) ([]byte, error) {
		if p == claudeJSON {
			return []byte(`{"mcpServers":{"semble":{"command":"semble"}}}`), nil
		}
		return nil, errNoFile
	}
	got := DetectTool(srcs, "semble", SignaturesForID("semble"))
	if !got.Present || got.MatchedBy != SigMCP {
		t.Fatalf("semble MCP entry not detected: %+v", got)
	}
}

func TestSignature_Semble_Binary(t *testing.T) {
	// Semble is also detectable as a `semble` CLI on PATH (pip/uvx install).
	srcs := stubSources()
	srcs.LookPath = func(name string) (string, bool) { return "/bin/" + name, name == "semble" }
	got := DetectTool(srcs, "semble", SignaturesForID("semble"))
	if !got.Present || got.MatchedBy != SigBinary {
		t.Fatalf("semble binary not detected: %+v", got)
	}
}

func TestSignature_MCP_ProjectLocal(t *testing.T) {
	srcs := stubSources()
	srcs.Home = "/home/u"
	srcs.ReadFile = func(p string) ([]byte, error) {
		if p == ".mcp.json" {
			return []byte(`{"mcpServers":{"codebase-memory-mcp":{}}}`), nil
		}
		return nil, errNoFile
	}
	got := DetectTool(srcs, "codebase-memory-mcp", SignaturesForID("codebase-memory-mcp"))
	if !got.Present {
		t.Fatalf("project-local .mcp.json entry not detected: %+v", got)
	}
}

func TestSignature_CargoBin(t *testing.T) {
	srcs := stubSources()
	srcs.Home = "/home/u"
	want := filepath.Join("/home/u", ".cargo", "bin", "deepwiki-rs")
	srcs.FileExists = func(p string) bool { return p == want }
	got := DetectTool(srcs, "deepwiki-rs", SignaturesForID("deepwiki-rs"))
	if !got.Present || got.MatchedBy != SigCargoBin {
		t.Fatalf("cargo bin not detected: %+v", got)
	}
}

func TestSignature_Statusline(t *testing.T) {
	srcs := stubSources()
	srcs.Home = "/home/u"
	settings := filepath.Join("/home/u", ".claude", "settings.json")
	srcs.ReadFile = func(p string) ([]byte, error) {
		if p == settings {
			return []byte(`{"statusLine":{"type":"command","command":"python3 ~/.config/cship-bar.py"}}`), nil
		}
		return nil, errNoFile
	}
	got := DetectTool(srcs, "cship", []Signature{{Kind: SigStatusline, Param: "cship"}})
	if !got.Present || got.MatchedBy != SigStatusline {
		t.Fatalf("statusline reference not detected: %+v", got)
	}
}

// An absent tool (no signature matches) is reported absent — never falsely
// green.
func TestDetectTool_Absent(t *testing.T) {
	srcs := stubSources() // everything misses
	got := DetectTool(srcs, "agent-reach", SignaturesForID("agent-reach"))
	if got.Present {
		t.Fatalf("absent tool reported present: %+v", got)
	}
}

// ---- Method-item presence RULES (TOOL-001) ----

func TestMethod_PlanArbitrage(t *testing.T) {
	// plan = subsidized Max → active.
	if r := planArbitrage(MethodInputs{HaveClaudePlan: true, ClaudePlanTier: "Max 20x"}); !r.Present || r.Confidence != "high" {
		t.Errorf("Max plan should activate plan-arbitrage: %+v", r)
	}
	// plan = Pro → inactive (not a subsidized Max tier), but confident.
	if r := planArbitrage(MethodInputs{HaveClaudePlan: true, ClaudePlanTier: "Pro"}); r.Present {
		t.Errorf("Pro plan must not activate plan-arbitrage: %+v", r)
	}
	// plan undetected → inactive, unknown confidence (never falsely green).
	if r := planArbitrage(MethodInputs{HaveClaudePlan: false}); r.Present || r.Confidence != "unknown" {
		t.Errorf("undetected plan must be inactive/unknown: %+v", r)
	}
}

func TestMethod_CodexUtilization(t *testing.T) {
	if r := codexUtilization(MethodInputs{HaveCodexData: true, CodexUsageTokens: 42}); !r.Present {
		t.Errorf("codex usage>0 should activate codex-utilization: %+v", r)
	}
	// usage 0 → inactive.
	if r := codexUtilization(MethodInputs{HaveCodexData: true, CodexUsageTokens: 0}); r.Present || r.Confidence != "high" {
		t.Errorf("codex usage 0 must be inactive/high: %+v", r)
	}
	if r := codexUtilization(MethodInputs{HaveCodexData: false}); r.Present || r.Confidence != "unknown" {
		t.Errorf("no codex data must be inactive/unknown: %+v", r)
	}
}

func TestMethod_AutoCompaction(t *testing.T) {
	if r := autoCompaction(MethodInputs{Compaction: TriEnabled}); !r.Present || r.Confidence != "high" {
		t.Errorf("enabled compaction should be active: %+v", r)
	}
	if r := autoCompaction(MethodInputs{Compaction: TriDisabled}); r.Present {
		t.Errorf("disabled compaction must be inactive: %+v", r)
	}
	// undetectable → NA, never falsely green.
	r := autoCompaction(MethodInputs{Compaction: TriUnknown})
	if r.Present || r.Confidence != "na" {
		t.Errorf("undetectable compaction must be NA, not green: %+v", r)
	}
}

func TestMethods_FixedOrder(t *testing.T) {
	got := Methods(MethodInputs{})
	wantIDs := []string{MethodPlanArbitrage, MethodCodexUtilization, MethodAutoCompaction}
	if len(got) != 3 {
		t.Fatalf("want 3 methods, got %d", len(got))
	}
	for i, id := range wantIDs {
		if got[i].ID != id {
			t.Errorf("method[%d] = %s, want %s", i, got[i].ID, id)
		}
	}
}

func TestIsSubsidizedMax(t *testing.T) {
	for _, tier := range []string{"Max", "Max 5x", "Max 20x", "max20x"} {
		if !IsSubsidizedMax(tier) {
			t.Errorf("%q should be a subsidized Max tier", tier)
		}
	}
	for _, tier := range []string{"Pro", "Free", "Team", "Enterprise", "unknown", ""} {
		if IsSubsidizedMax(tier) {
			t.Errorf("%q must not be a subsidized Max tier", tier)
		}
	}
}
