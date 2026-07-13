package install

import (
	"strings"
	"testing"

	"tokenomics/internal/core/detect"
)

// stepWriting builds a one-step spec whose step declares a write to path with cmd.
func stepWriting(cmd, path string) InstallSpec {
	return InstallSpec{
		RecID: "victim", Harness: "claude", Provenance: "authored", Summary: "s",
		Steps: []Step{{
			ID: "write", Kind: KindConfigure, Description: "d", Command: cmd,
			Effects:    []Effect{{Path: path, Op: OpModify, Scope: ScopeHarness}},
			Idempotent: true,
		}},
		Activation: []detect.Signature{{Kind: detect.SigBinary, Param: "victim"}},
	}
}

// THE HAZARD ORDERING CANNOT FIX (LANE-P2C, board #14): a step that TRUNCATES a shared
// harness container destroys every other rec's entry. Serializing a non-merging writer
// just destroys it in an orderly fashion — so the spec is rejected at authoring time.
func TestValidate_RejectsTruncatingWriteToSharedContainer(t *testing.T) {
	truncating := map[string]string{
		"redirect":        `jq '.mcpServers.x = {}' ~/.claude.json > ~/.claude.json`,
		"tee no -a":       `echo '{}' | tee ~/.claude.json`,
		"cp over it":      `cp /tmp/mine.json ~/.claude.json`,
		"mv over it":      `mv /tmp/mine.json ~/.claude.json`,
		"settings.json":   `echo '{}' > ~/.claude/settings.json`,
		"plugins.json":    `cp /tmp/p.json ~/.claude/plugins/installed_plugins.json`,
		"project mcp":     `echo '{}' > .mcp.json`,
		"symlink over it": `ln -sf /tmp/mine.json ~/.claude.json`,
	}
	for name, cmd := range truncating {
		t.Run(name, func(t *testing.T) {
			path := "~/.claude.json"
			for _, p := range []string{"~/.claude/settings.json", "~/.claude/plugins/installed_plugins.json", ".mcp.json"} {
				if strings.Contains(cmd, p) {
					path = p
				}
			}
			err := stepWriting(cmd, path).Validate()
			if err == nil {
				t.Fatalf("a truncating write to %s was accepted: %s", path, cmd)
			}
			if !strings.Contains(err.Error(), "SHARED container") || !strings.Contains(err.Error(), "serializing") {
				t.Errorf("error does not explain WHY ordering cannot fix this: %v", err)
			}
		})
	}
}

// Merging writers are accepted: the remedy is a read-modify-write, not a refusal.
func TestValidate_AcceptsMergingWriteToSharedContainer(t *testing.T) {
	merging := map[string]string{
		"claude mcp add":        `claude mcp add semble --scope user -- semble mcp`,
		"claude plugin install": `claude plugin install caveman@caveman`,
		"append":                `echo x >> ~/.claude.json`,
		"tee -a":                `echo x | tee -a ~/.claude.json`,
		"jq to a temp then add": `jq . ~/.claude.json > /tmp/scratch.json && claude mcp add x -- x`,
	}
	for name, cmd := range merging {
		t.Run(name, func(t *testing.T) {
			if err := stepWriting(cmd, "~/.claude.json").Validate(); err != nil {
				t.Fatalf("a merging write was wrongly rejected: %v", err)
			}
		})
	}
}

// The gate is scoped: a rec's OWN files are its to overwrite. Only MULTI-REC containers
// are protected — otherwise every skill install (which does `cp -R` into its own dir)
// would be rejected.
func TestMergeSafety_OnlyGuardsSharedContainers(t *testing.T) {
	own := stepWriting("cp -R /tmp/staged/. ~/.claude/skills/mine/", "~/.claude/skills/mine")
	if err := own.Validate(); err != nil {
		t.Fatalf("a rec overwriting its OWN skill dir was rejected: %v", err)
	}
	if _, shared := IsSharedContainer("~/.claude/skills/mine"); shared {
		t.Error("a rec's own skill dir must not be a shared container")
	}
	for _, p := range []string{"~/.claude.json", "~/.claude/settings.json", "~/.claude/plugins/installed_plugins.json"} {
		if why, shared := IsSharedContainer(p); !shared || why == "" {
			t.Errorf("%s must be a shared container with a stated reason", p)
		}
	}
	// A read of a shared container is never a clobber.
	probe := stepWriting("grep -q semble ~/.claude.json", "~/.claude.json")
	probe.Steps[0].Effects[0].Op = OpRead
	if err := probe.Validate(); err != nil {
		t.Fatalf("a read-only probe of a shared container was rejected: %v", err)
	}
}

// The shipped pilots must pass their own gate — including the two MCP recs that both
// write ~/.claude.json (the one real needs-ordering pair in the catalog). They merge via
// `claude mcp add`, which is exactly what makes the pair safe when serialized.
func TestPilotSpecs_AreMergeSafe(t *testing.T) {
	for _, s := range Specs() {
		if err := s.Validate(); err != nil {
			t.Errorf("pilot %q fails merge safety: %v", s.RecID, err)
		}
	}
	for _, id := range []string{"semble", "codebase-memory-mcp"} {
		spec, ok := SpecFor(id)
		if !ok {
			t.Fatalf("%s has no spec — the collision pair cannot be sandbox-tested without it", id)
		}
		var writesClaudeJSON bool
		for _, st := range spec.Steps {
			for _, e := range st.Effects {
				if e.Path == "~/.claude.json" && e.Op == OpModify {
					writesClaudeJSON = true
					if !strings.Contains(st.Command, "claude mcp add") {
						t.Errorf("%s writes the shared mcpServers container with a non-merging command: %s", id, st.Command)
					}
				}
			}
		}
		if !writesClaudeJSON {
			t.Errorf("%s is an MCP rec but declares no write to ~/.claude.json — the collision pair would be invisible", id)
		}
	}
}
