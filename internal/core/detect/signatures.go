package detect

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

// SigKind is one distribution form a recommendation tool can be installed as.
// Each kind has a documented detection method (TOOL-001). A tool may declare
// several signatures; the tool is present if ANY of them matches.
type SigKind string

const (
	// SigBinary matches an executable on PATH (npm/pip CLI, standalone binary).
	SigBinary SigKind = "binary"
	// SigSkillDir matches a Claude skill directory ~/.claude/skills/<name>/SKILL.md
	// (or the project-local .claude/skills/<name>/SKILL.md).
	SigSkillDir SigKind = "skill_dir"
	// SigMCP matches an mcpServers entry named <name> in ~/.claude.json or a
	// project-local .mcp.json.
	SigMCP SigKind = "mcp"
	// SigCargoBin matches a Rust binary installed at ~/.cargo/bin/<name>.
	SigCargoBin SigKind = "cargo_bin"
	// SigStatusline matches when the ~/.claude/settings.json statusLine.command
	// references <name> (substring match) — how a statusline tool like cship shows up.
	SigStatusline SigKind = "statusline"
	// SigPlugin matches a Claude PLUGIN installed from a marketplace: an entry keyed
	// "<plugin>@<marketplace>" in ~/.claude/plugins/installed_plugins.json. A plugin
	// ships its skills under ~/.claude/plugins/cache/<marketplace>/<plugin>/, NOT under
	// ~/.claude/skills/ — so SigSkillDir cannot see it (the caveman false-absent bug).
	SigPlugin SigKind = "plugin"
)

// Signature is one presence test: a kind plus its parameter (the binary name,
// skill name, MCP server name, cargo bin name, or statusline reference token).
type Signature struct {
	Kind  SigKind `json:"kind"`
	Param string  `json:"param"`
}

// ToolResult is one catalog tool's presence outcome. Present drives green
// rendering (TOOL-001) and must be detection-driven, never falsely green.
// MatchedBy names the signature kind that fired, for transparency/evidence.
type ToolResult struct {
	ID         string  `json:"id"`
	Present    bool    `json:"present"`
	Confidence string  `json:"confidence"`
	MatchedBy  SigKind `json:"matched_by,omitempty"`
}

// signatureTable maps a recommendation ID to its detection signatures. A tool
// absent from the table falls back to a single binary-on-PATH signature named
// after its ID (SignaturesForID), so a newly registered catalog entry is still
// detectable without editing this table.
func signatureTable() map[string][]Signature {
	return map[string][]Signature{
		// cship is a Rust statusline: detectable both as a binary on PATH and
		// via the statusLine.command reference in settings.json.
		"cship": {{Kind: SigBinary, Param: "cship"}, {Kind: SigStatusline, Param: "cship"}},
		// No-brainer skills ship as Claude skills.
		"ponytail": {{Kind: SigSkillDir, Param: "ponytail"}},
		// caveman is distributed as a marketplace PLUGIN (installed_plugins.json →
		// "caveman@caveman", skills under plugins/cache/…), but a user may equally
		// drop it in as a plain skill dir. Detect BOTH — present if either fires.
		// Before the plugin signature existed, a correctly installed, actively
		// running caveman detected as ABSENT.
		"caveman": {{Kind: SigPlugin, Param: "caveman"}, {Kind: SigSkillDir, Param: "caveman"}},
		// Semble ships primarily as a pip/uvx MCP server (uvx --from semble[mcp]
		// semble) that also exposes a `semble` CLI on PATH, and optionally as a
		// Claude skill — detect any of the three (present if ANY matches).
		"semble":   {{Kind: SigMCP, Param: "semble"}, {Kind: SigBinary, Param: "semble"}, {Kind: SigSkillDir, Param: "semble"}},
		"headroom": {{Kind: SigSkillDir, Param: "headroom"}},
		// fire17's own skills. These three shipped with NO table entry, so the old
		// id-fallback probed for BINARIES named `nexus`/`choreo`/`progress-report` —
		// which have never existed. All three are skill DIRECTORIES, and all three were
		// installed and active on the author's machine while the product reported them
		// absent. A wrong probe is worse than no probe: it answers with confidence.
		"nexus":           {{Kind: SigSkillDir, Param: "nexus"}},
		"choreo":          {{Kind: SigSkillDir, Param: "choreo"}},
		"progress-report": {{Kind: SigSkillDir, Param: "progress-report"}},
		// MCP servers.
		"codebase-memory-mcp": {{Kind: SigMCP, Param: "codebase-memory-mcp"}},
		// Rust tools install to ~/.cargo/bin.
		"deepwiki-rs": {{Kind: SigCargoBin, Param: "deepwiki-rs"}, {Kind: SigBinary, Param: "deepwiki-rs"}},
		// Super tools default to a binary on PATH.
		"agent-reach":          {{Kind: SigBinary, Param: "agent-reach"}},
		"no-mistakes-pipeline": {{Kind: SigBinary, Param: "no-mistakes"}},
		"babysitter":           {{Kind: SigBinary, Param: "babysitter"}},
	}
}

// SignaturesForID returns the signatures for a recommendation ID, defaulting to
// nothing when the rec has no declared signature.
//
// It used to fall back to "a binary on PATH named after the rec id". That is a FAKE
// PROBE for anything that is not tool-shaped: the practice recs (`claude-codex-deferral`,
// `model-auto-select` — workflow habits, not artifacts) were being "proven absent" by
// looking for executables that were never meant to exist, and DetectTool stamped that
// non-answer Confidence "high". It is the same lie as an unprobed rec reading as absent,
// except it wears a signature — so the Unprobeable flag could not catch it.
//
// A rec with no signature now returns NO signatures, which the engine reports as
// UNKNOWN (absence unproven) rather than a proven absence. Adding a rec therefore forces
// a choice — write a real probe, or declare it unprobeable — and TestEveryRecIsProbedOrDeclared
// fails the build if you do neither. Absence is a claim; it has to be earned.
func SignaturesForID(id string) []Signature {
	return signatureTable()[id]
}

// HasSignatureEntry reports whether a rec has a DECLARED signature (as opposed to
// silently inheriting a fabricated one, which is no longer possible).
func HasSignatureEntry(id string) bool {
	_, ok := signatureTable()[id]
	return ok
}

// DetectTool evaluates a tool's signatures and returns its presence. Confidence
// is "high" for a definite match (a real signature fired), otherwise "high" for
// a definite absence too — presence detection here is deterministic, so the
// confidence reflects the match rather than statistical doubt.
func DetectTool(srcs Sources, id string, sigs []Signature) ToolResult {
	res := ToolResult{ID: id, Confidence: "high"}
	for _, sig := range sigs {
		if evalSignature(srcs, sig) {
			res.Present = true
			res.MatchedBy = sig.Kind
			return res
		}
	}
	return res
}

// evalSignature runs one signature against the sources. Any missing seam or
// unreadable file is treated as "not present" rather than an error.
func evalSignature(srcs Sources, sig Signature) bool {
	switch sig.Kind {
	case SigBinary:
		if srcs.LookPath == nil {
			return false
		}
		_, found := srcs.LookPath(sig.Param)
		return found
	case SigSkillDir:
		return skillDirPresent(srcs, sig.Param)
	case SigMCP:
		return mcpEntryPresent(srcs, sig.Param)
	case SigCargoBin:
		if srcs.FileExists == nil || srcs.Home == "" {
			return false
		}
		return srcs.FileExists(filepath.Join(srcs.Home, ".cargo", "bin", sig.Param))
	case SigStatusline:
		return statuslineReferences(srcs, sig.Param)
	case SigPlugin:
		return pluginInstalled(srcs, sig.Param)
	default:
		return false
	}
}

// pluginInstalled reports whether a Claude plugin named name is installed from any
// marketplace: ~/.claude/plugins/installed_plugins.json keys it "<plugin>@<marketplace>"
// (e.g. "caveman@caveman"), so the marketplace half is matched with a wildcard — a
// plugin installed from a fork or a renamed marketplace still counts as present.
// installed_plugins.json is the AUTHORITATIVE record (the cache dir can hold a stale
// download for an uninstalled plugin), so it is the only file consulted.
func pluginInstalled(srcs Sources, name string) bool {
	if srcs.ReadFile == nil || srcs.Home == "" || name == "" {
		return false
	}
	data, err := srcs.ReadFile(filepath.Join(srcs.Home, ".claude", "plugins", "installed_plugins.json"))
	if err != nil {
		return false
	}
	var doc struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return false
	}
	for key := range doc.Plugins {
		plugin, _, found := strings.Cut(key, "@")
		if !found {
			plugin = key // tolerate a marketplace-less key rather than missing a real install
		}
		if plugin == name {
			return true
		}
	}
	return false
}

// skillDirPresent reports whether a Claude skill named name is installed either
// globally (~/.claude/skills/<name>/SKILL.md) or in the current project
// (.claude/skills/<name>/SKILL.md).
func skillDirPresent(srcs Sources, name string) bool {
	if srcs.FileExists == nil {
		return false
	}
	if srcs.Home != "" {
		if srcs.FileExists(filepath.Join(srcs.Home, ".claude", "skills", name, "SKILL.md")) {
			return true
		}
	}
	return srcs.FileExists(filepath.Join(".claude", "skills", name, "SKILL.md"))
}

// mcpEntryPresent reports whether an mcpServers entry named name exists in the
// global ~/.claude.json or a project-local .mcp.json.
func mcpEntryPresent(srcs Sources, name string) bool {
	if srcs.ReadFile == nil {
		return false
	}
	paths := []string{".mcp.json"}
	if srcs.Home != "" {
		paths = append([]string{filepath.Join(srcs.Home, ".claude.json")}, paths...)
	}
	for _, p := range paths {
		data, err := srcs.ReadFile(p)
		if err != nil {
			continue
		}
		var doc struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if json.Unmarshal(data, &doc) != nil {
			continue
		}
		if _, ok := doc.MCPServers[name]; ok {
			return true
		}
	}
	return false
}

// statuslineReferences reports whether ~/.claude/settings.json statusLine
// command mentions ref (case-insensitive substring). This is how a statusline
// tool such as cship is detected even when its launcher script is what the
// command names.
func statuslineReferences(srcs Sources, ref string) bool {
	if srcs.ReadFile == nil || srcs.Home == "" {
		return false
	}
	data, err := srcs.ReadFile(filepath.Join(srcs.Home, ".claude", "settings.json"))
	if err != nil {
		return false
	}
	var doc struct {
		StatusLine struct {
			Command string `json:"command"`
		} `json:"statusLine"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return false
	}
	return strings.Contains(strings.ToLower(doc.StatusLine.Command), strings.ToLower(ref))
}

// ---------------------------------------------------------------------------
// Method-item presence rules (plan-arbitrage / codex-utilization /
// auto-compaction). These recommendations are not distributed as skills or
// binaries; presence is decided by defined RULES so they are never falsely
// green (TOOL-001).
// ---------------------------------------------------------------------------

// Tristate is a three-valued detection outcome used where "not detected" must
// be distinguishable from "detected off" so a rule never reports a false green.
type Tristate int

const (
	// TriUnknown means the setting could not be detected → NA, never green.
	TriUnknown Tristate = iota
	// TriEnabled means the setting is detectably on.
	TriEnabled
	// TriDisabled means the setting is detectably off.
	TriDisabled
)

// MethodInputs are the resolved facts the method rules consume.
type MethodInputs struct {
	// ClaudePlanTier is the resolved Claude plan tier (e.g. "Max 20x"); used to
	// decide plan-arbitrage.
	ClaudePlanTier string
	// HaveClaudePlan is true when the plan was actually detected (not a guess).
	HaveClaudePlan bool
	// CodexUsageTokens is the Codex token usage observed in the window; >0 makes
	// codex-utilization active.
	CodexUsageTokens int64
	// HaveCodexData is true when Codex usage data was actually read.
	HaveCodexData bool
	// Compaction is the detected state of the auto-compaction setting.
	Compaction Tristate
}

// MethodResult is one method-item's rule outcome. Present drives green; a rule
// that cannot detect its input yields Present=false with an "na"/"unknown"
// confidence so it is never falsely green.
type MethodResult struct {
	ID         string `json:"id"`
	Present    bool   `json:"present"`
	Confidence string `json:"confidence"`
	Note       string `json:"note,omitempty"`
}

// Method IDs are shared with the recommendation catalog.
const (
	MethodPlanArbitrage    = "plan-arbitrage"
	MethodCodexUtilization = "codex-utilization"
	MethodAutoCompaction   = "auto-compaction"
)

// Methods evaluates the three method-item presence rules and returns them in a
// fixed order (plan-arbitrage, codex-utilization, auto-compaction).
func Methods(in MethodInputs) []MethodResult {
	return []MethodResult{
		planArbitrage(in),
		codexUtilization(in),
		autoCompaction(in),
	}
}

// planArbitrage is active when the detected Claude plan is a subsidized Max
// tier. Without a detected plan it is inactive with "unknown" confidence.
func planArbitrage(in MethodInputs) MethodResult {
	r := MethodResult{ID: MethodPlanArbitrage}
	if !in.HaveClaudePlan {
		r.Confidence = "unknown"
		r.Note = "Claude plan undetected"
		return r
	}
	r.Confidence = "high"
	if IsSubsidizedMax(in.ClaudePlanTier) {
		r.Present = true
		r.Note = "on subsidized Max plan (" + in.ClaudePlanTier + ")"
	} else {
		r.Note = "plan " + in.ClaudePlanTier + " is not a subsidized Max tier"
	}
	return r
}

// codexUtilization is active when Codex usage in the window is > 0.
func codexUtilization(in MethodInputs) MethodResult {
	r := MethodResult{ID: MethodCodexUtilization}
	if !in.HaveCodexData {
		r.Confidence = "unknown"
		r.Note = "no Codex usage data"
		return r
	}
	r.Confidence = "high"
	if in.CodexUsageTokens > 0 {
		r.Present = true
		r.Note = "Codex usage detected in window"
	} else {
		r.Note = "no Codex usage in window"
	}
	return r
}

// autoCompaction is active only when the compaction setting is detectably
// enabled. When the setting cannot be detected it is NA (Present=false,
// confidence "na") — never falsely green.
func autoCompaction(in MethodInputs) MethodResult {
	r := MethodResult{ID: MethodAutoCompaction}
	switch in.Compaction {
	case TriEnabled:
		r.Present = true
		r.Confidence = "high"
		r.Note = "auto-compaction enabled"
	case TriDisabled:
		r.Confidence = "high"
		r.Note = "auto-compaction setting disabled"
	default:
		r.Confidence = "na"
		r.Note = "auto-compaction setting not detectable (NA)"
	}
	return r
}

// IsSubsidizedMax reports whether a resolved plan tier is a subsidized Max tier
// (Max, Max 5x, Max 20x) — the condition for plan-arbitrage. Pro/Free/Team/
// Enterprise/unknown are not.
func IsSubsidizedMax(tier string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(tier)), "max")
}
