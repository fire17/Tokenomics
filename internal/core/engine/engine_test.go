package engine

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"tokenomics/internal/core/detect"
)

// injectedSources returns a fully deterministic detect.Sources modeling a
// machine where: claude+codex are on PATH with versions; the Keychain holds the
// Claude OAuth item; the Claude plan is a subsidized Max tier; cship is present
// (binary + statusline); Codex has usage on the free plan; and auto-compaction
// is undetectable. It proves the detection→snapshot handoff without touching
// the real machine (AGENTS.md "Testable seams required").
func injectedSources() detect.Sources {
	return detect.Sources{
		Home: "/home/tester",
		LookPath: func(name string) (string, bool) {
			switch name {
			case "claude":
				return "/bin/claude", true
			case "codex":
				return "/bin/codex", true
			case "cship":
				return "/home/tester/.local/bin/cship", true
			}
			return "", false
		},
		Run: func(_ context.Context, name string, _ ...string) (string, error) {
			switch {
			case bytes.Contains([]byte(name), []byte("claude")):
				return "2.1.197 (Claude Code)", nil
			case bytes.Contains([]byte(name), []byte("codex")):
				return "codex-cli 0.129.0-alpha.15", nil
			}
			return "", errors.New("no version")
		},
		FileExists: func(string) bool { return false },
		ReadFile:   func(string) ([]byte, error) { return nil, errors.New("absent") },
		Getenv:     func(string) string { return "" },
		Keychain: func(service string) (bool, error) {
			return service == detect.ClaudeKeychainService, nil // OAuth item present
		},
		Account: func() (detect.Account, bool) {
			return detect.Account{OrganizationRateLimitTier: "default_claude_max_20x"}, true
		},
		CodexRollout: func() (detect.CodexRollout, bool) {
			return detect.CodexRollout{PlanType: "free", TotalTokens: 242236}, true
		},
	}
}

func TestAssemble_DetectionWiredIntoSnapshot(t *testing.T) {
	srcs := injectedSources()
	snap, err := Assemble(context.Background(), Options{
		ToolVersion:   "test",
		Now:           time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
		DetectSources: &srcs,
	})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}

	// Harnesses: claude present with version+plan+auth; codex present with plan.
	byName := map[string]int{}
	for i, h := range snap.Harnesses {
		byName[h.Name] = i
	}
	claude := snap.Harnesses[byName["claude"]]
	if !claude.Present || claude.Version != "2.1.197" {
		t.Errorf("claude harness = %+v", claude)
	}
	if claude.Plan != "Max 20x" {
		t.Errorf("claude plan = %q, want Max 20x", claude.Plan)
	}
	if claude.AuthMode != detect.AuthOAuth {
		t.Errorf("claude auth = %q, want oauth", claude.AuthMode)
	}
	codex := snap.Harnesses[byName["codex"]]
	if !codex.Present || codex.Version != "0.129.0-alpha.15" || codex.Plan != "free" {
		t.Errorf("codex harness = %+v", codex)
	}

	// Detection summary: Claude auth + plan confidence.
	if snap.Detection.AuthMode != detect.AuthOAuth {
		t.Errorf("detection auth = %q", snap.Detection.AuthMode)
	}
	if snap.Detection.PlanConfidence != "high" {
		t.Errorf("plan confidence = %q, want high", snap.Detection.PlanConfidence)
	}

	// Method rules: plan-arbitrage active (Max), codex-utilization active
	// (usage>0), auto-compaction NA (undetectable → never falsely green).
	methods := map[string]bool{}
	conf := map[string]string{}
	for _, m := range snap.Detection.Methods {
		methods[m.ID] = m.Present
		conf[m.ID] = m.Confidence
	}
	if !methods["plan-arbitrage"] {
		t.Error("plan-arbitrage should be active on a Max plan")
	}
	if !methods["codex-utilization"] {
		t.Error("codex-utilization should be active with usage>0")
	}
	if methods["auto-compaction"] || conf["auto-compaction"] != "na" {
		t.Errorf("auto-compaction must be NA when undetectable, got present=%v conf=%q", methods["auto-compaction"], conf["auto-compaction"])
	}

	// Catalog: cship present (green), an absent tool absent.
	catPresent := map[string]bool{}
	for _, c := range snap.Catalog {
		catPresent[c.ID] = c.Present
	}
	if !catPresent["cship"] {
		t.Error("cship should be detected present (green)")
	}
	if catPresent["ponytail"] {
		t.Error("ponytail is absent and must not be green")
	}
	if !catPresent["plan-arbitrage"] {
		t.Error("plan-arbitrage catalog entry should reflect the active method rule")
	}
}

// Blocked/empty machine: nothing detected, everything degrades to absent/
// unknown, no crash — and no secret values anywhere in the JSON.
func TestAssemble_EmptyMachineDegradesGracefully(t *testing.T) {
	srcs := detect.Sources{
		Home:         "/home/tester",
		LookPath:     func(string) (string, bool) { return "", false },
		Run:          func(context.Context, string, ...string) (string, error) { return "", errors.New("x") },
		FileExists:   func(string) bool { return false },
		ReadFile:     func(string) ([]byte, error) { return nil, errors.New("x") },
		Getenv:       func(string) string { return "" },
		Keychain:     func(string) (bool, error) { return false, errors.New("blocked") },
		Account:      func() (detect.Account, bool) { return detect.Account{}, false },
		CodexRollout: func() (detect.CodexRollout, bool) { return detect.CodexRollout{}, false },
	}
	snap, err := Assemble(context.Background(), Options{Now: time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC), DetectSources: &srcs})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	for _, h := range snap.Harnesses {
		if h.Present {
			t.Errorf("%s should be absent on empty machine", h.Name)
		}
	}
	if snap.Detection.AuthMode != detect.AuthUnknown {
		t.Errorf("auth should be unknown when blocked, got %q", snap.Detection.AuthMode)
	}
	for _, m := range snap.Detection.Methods {
		if m.Present {
			t.Errorf("method %s must not be falsely green on empty machine", m.ID)
		}
	}
	// JSON must be emittable and carry no injected secret markers.
	data, err := snap.JSON()
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if bytes.Contains(data, []byte("sk-")) || bytes.Contains(data, []byte("secret")) {
		t.Error("snapshot JSON contains a secret-looking value")
	}
}
