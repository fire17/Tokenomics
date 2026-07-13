package install

import (
	"sort"

	"tokenomics/internal/core/detect"
)

// The pilot spec set (P2a). Three recs, chosen because their activation
// signatures ALREADY exist in detect.signatureTable() — so "installed" is proven
// by the same detector the rest of the product uses, with zero new detection code:
//
//	caveman  → skill_dir   (shipped as a marketplace PLUGIN — see the detection gap on cavemanSpec)
//	ponytail → skill_dir   (a Claude skill)
//	semble   → mcp|binary  (a uvx-run MCP server that also exposes a CLI)
//
// Every command below is Provenance "authored": written, NEVER executed anywhere
// (this package cannot execute). They stay unverified until a sandbox run (P2b)
// earns them "verified".
//
// Two-stage shape, deliberate: each spec FETCHES into the tool's own config dir
// (ScopeToolConfig — always allowed under hard rule 2) and only then LINKS the
// staged content into the harness (ScopeHarness — the consent-gated write). The
// split is what makes a per-file diff preview and a backup+restore rollback
// possible, and it keeps every non-final step legal under today's rules.

// stagingDir is the tool-owned staging root (resolved at execute time via
// safeio.ConfigPath — displayed here in home-relative form so plans stay
// host-independent and byte-deterministic).
const stagingDir = "~/.config/tokenomics/install/staging"

func skillSpec(recID, repo, summary string) InstallSpec {
	skillDir := "~/.claude/skills/" + recID
	staged := stagingDir + "/" + recID
	return InstallSpec{
		RecID:      recID,
		Harness:    "claude",
		Provenance: "authored",
		Summary:    summary,
		Requires: []Requirement{
			{Binary: "git", Why: "clone the skill source", Hint: "xcode-select --install (macOS) or brew install git"},
		},
		Steps: []Step{
			{
				ID:          "preflight-present",
				Kind:        KindPreflight,
				Description: "skip early if the skill is already installed",
				Command:     "test -f " + skillDir + "/SKILL.md && echo already-installed",
				Effects:     []Effect{{Path: skillDir + "/SKILL.md", Op: OpRead, Scope: ScopeHarness}},
				Idempotent:  true,
			},
			{
				ID:          "fetch-source",
				Kind:        KindInstall,
				Description: "clone (or refresh) the skill source into the tool's own staging dir",
				Command:     "mkdir -p " + staged + " && git clone --depth 1 " + repo + " " + staged + " 2>/dev/null || git -C " + staged + " pull --ff-only",
				Effects:     []Effect{{Path: staged, Op: OpCreate, Scope: ScopeToolConfig}},
				Idempotent:  true,
			},
			{
				ID:          "link-skill",
				Kind:        KindConfigure,
				Description: "place the staged skill into the Claude skills dir (HARNESS WRITE — consent-gated)",
				Command:     "mkdir -p " + skillDir + " && cp -R " + staged + "/. " + skillDir + "/",
				Effects: []Effect{
					{Path: skillDir, Op: OpCreate, Scope: ScopeHarness},
					{Path: skillDir + "/SKILL.md", Op: OpCreate, Scope: ScopeHarness},
				},
				Idempotent: true,
				Rollback:   "rm -rf " + skillDir,
			},
			{
				ID:          "verify-skill",
				Kind:        KindVerify,
				Description: "prove the skill file landed where the detector looks for it",
				Command:     "test -f " + skillDir + "/SKILL.md",
				Effects:     []Effect{{Path: skillDir + "/SKILL.md", Op: OpRead, Scope: ScopeHarness}},
				Idempotent:  true,
			},
		},
		Activation: detect.SignaturesForID(recID),
		Rollback: []Step{
			{
				ID:          "restore-skill",
				Kind:        KindConfigure,
				Description: "remove the installed skill dir and restore the pre-install backup if one exists",
				Command:     "rm -rf " + skillDir + " && cp -R " + stagingDir + "/backup/" + recID + "/. " + skillDir + "/ 2>/dev/null || true",
				Effects:     []Effect{{Path: skillDir, Op: OpModify, Scope: ScopeHarness}},
				Idempotent:  true,
			},
		},
		Notes: "activation is the detector's skill_dir signature — the same test `tokenomics recs status` runs.",
	}
}

// cavemanSpec installs caveman the way it is ACTUALLY distributed (verified
// against this machine's ~/.claude/plugins/known_marketplaces.json): a Claude
// PLUGIN from the JuliusBrussee/caveman marketplace, not a cloned skill dir.
//
// DETECTION GAP (found while authoring this spec, hand to P2c): the detector's
// caveman signature is skill_dir "caveman" (detect/signatures.go:58), which looks
// in ~/.claude/skills/<name>/SKILL.md — but a marketplace plugin lands under
// ~/.claude/plugins/cache/<marketplace>/<plugin>/. So a correctly installed
// caveman is reported ABSENT. The activation signatures below stay bound to
// detect.SignaturesForID (one notion of "installed", never two); fixing the
// signature belongs to the detector, not to this package.
func cavemanSpec() InstallSpec {
	return InstallSpec{
		RecID:      "caveman",
		Harness:    "claude",
		Provenance: "authored",
		Summary:    "Install the caveman output-style plugin (ultra-compressed replies) from its Claude plugin marketplace.",
		Requires: []Requirement{
			{Binary: "claude", Why: "the plugin marketplace/install commands are Claude Code's", Hint: "install Claude Code"},
		},
		Steps: []Step{
			{
				ID:          "preflight-present",
				Kind:        KindPreflight,
				Description: "skip early if the plugin is already installed",
				Command:     "claude plugin list 2>/dev/null | grep -q 'caveman@caveman' && echo already-installed",
				Effects:     []Effect{{Path: "~/.claude/plugins/installed_plugins.json", Op: OpRead, Scope: ScopeHarness}},
				Idempotent:  true,
			},
			{
				ID:          "add-marketplace",
				Kind:        KindInstall,
				Description: "register the caveman plugin marketplace (HARNESS WRITE — consent-gated)",
				Command:     "claude plugin marketplace add JuliusBrussee/caveman",
				Effects:     []Effect{{Path: "~/.claude/plugins/known_marketplaces.json", Op: OpModify, Scope: ScopeHarness}},
				Idempotent:  true,
				Rollback:    "claude plugin marketplace remove caveman",
			},
			{
				ID:          "install-plugin",
				Kind:        KindConfigure,
				Description: "install the plugin from that marketplace (HARNESS WRITE — consent-gated)",
				Command:     "claude plugin install caveman@caveman",
				Effects: []Effect{
					{Path: "~/.claude/plugins/installed_plugins.json", Op: OpModify, Scope: ScopeHarness},
					{Path: "~/.claude/plugins/cache/caveman", Op: OpCreate, Scope: ScopeHarness},
				},
				Idempotent: false,
				Rollback:   "claude plugin uninstall caveman@caveman",
			},
			{
				ID:          "verify-plugin",
				Kind:        KindVerify,
				Description: "prove the plugin is registered with the harness",
				Command:     "claude plugin list 2>/dev/null | grep -q 'caveman@caveman'",
				Effects:     []Effect{{Path: "~/.claude/plugins/installed_plugins.json", Op: OpRead, Scope: ScopeHarness}},
				Idempotent:  true,
			},
		},
		Activation: detect.SignaturesForID("caveman"),
		Rollback: []Step{
			{
				ID:          "uninstall-plugin",
				Kind:        KindConfigure,
				Description: "uninstall the plugin and drop its marketplace",
				Command:     "claude plugin uninstall caveman@caveman; claude plugin marketplace remove caveman",
				Effects:     []Effect{{Path: "~/.claude/plugins/installed_plugins.json", Op: OpModify, Scope: ScopeHarness}},
				Idempotent:  true,
			},
		},
		Notes: "DETECTION GAP: detect's caveman signature is skill_dir, but the plugin installs under ~/.claude/plugins/cache — a correctly installed caveman detects as ABSENT. Hand to P2c/detect, do not paper over it here.",
	}
}

// specs is the authored pilot set, keyed by rec id.
func specs() map[string]InstallSpec {
	return map[string]InstallSpec{
		"caveman": cavemanSpec(),
		"ponytail": skillSpec("ponytail",
			"https://github.com/DietrichGebert/ponytail.git",
			"Install the ponytail minimalism ruleset as a Claude skill."),
		"semble": {
			RecID:      "semble",
			Harness:    "claude",
			Provenance: "authored",
			Summary:    "Install Semble as an MCP server (uvx-run) so code search stops burning grep/read tokens.",
			Requires: []Requirement{
				{Binary: "uv", Why: "run the semble MCP server via uvx", Hint: "brew install uv"},
				{Binary: "claude", Why: "register the MCP server with the Claude harness", Hint: "install Claude Code"},
			},
			Steps: []Step{
				{
					ID:          "preflight-present",
					Kind:        KindPreflight,
					Description: "skip early if semble is already a registered MCP server",
					Command:     "claude mcp list 2>/dev/null | grep -q '^semble' && echo already-installed",
					Effects:     []Effect{{Path: "~/.claude.json", Op: OpRead, Scope: ScopeHarness}},
					Idempotent:  true,
				},
				{
					ID:          "warm-package",
					Kind:        KindDep,
					Description: "pre-fetch the semble package into the uv cache so first use is not a cold install",
					Command:     "uvx --from 'semble[mcp]' semble --help >/dev/null",
					Effects:     []Effect{{Path: "~/.cache/uv", Op: OpModify, Scope: ScopeSystem}},
					Idempotent:  true,
				},
				{
					ID:          "register-mcp",
					Kind:        KindConfigure,
					Description: "add the semble MCP server to the Claude harness (HARNESS WRITE — consent-gated)",
					Command:     "claude mcp add semble --scope user -- uvx --from 'semble[mcp]' semble mcp",
					Effects:     []Effect{{Path: "~/.claude.json", Op: OpModify, Scope: ScopeHarness}},
					Idempotent:  false,
					Rollback:    "claude mcp remove semble --scope user",
				},
				{
					ID:          "verify-mcp",
					Kind:        KindVerify,
					Description: "prove the server is registered and answers",
					Command:     "claude mcp list 2>/dev/null | grep -q '^semble'",
					Effects:     []Effect{{Path: "~/.claude.json", Op: OpRead, Scope: ScopeHarness}},
					Idempotent:  true,
				},
			},
			Activation: detect.SignaturesForID("semble"),
			Rollback: []Step{
				{
					ID:          "unregister-mcp",
					Kind:        KindConfigure,
					Description: "remove the semble MCP server registration",
					Command:     "claude mcp remove semble --scope user",
					Effects:     []Effect{{Path: "~/.claude.json", Op: OpModify, Scope: ScopeHarness}},
					Idempotent:  true,
				},
			},
			Notes: "mcp registration edits ~/.claude.json — the one write in this spec that a per-file diff preview must show verbatim.",
		},
	}
}

// SpecFor returns the authored install spec for a rec id.
func SpecFor(recID string) (InstallSpec, bool) {
	s, ok := specs()[recID]
	return s, ok
}

// SpecIDs lists the rec ids that have an authored install spec, sorted.
func SpecIDs() []string {
	m := specs()
	out := make([]string, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Specs returns every authored spec, sorted by rec id (deterministic).
func Specs() []InstallSpec {
	out := make([]InstallSpec, 0, len(specs()))
	for _, id := range SpecIDs() {
		s, _ := SpecFor(id)
		out = append(out, s)
	}
	return out
}
