package detect

import (
	"path/filepath"
	"strings"
	"testing"
)

// realInstalledPlugins is the shape Claude Code actually writes (verified against
// this machine's ~/.claude/plugins/installed_plugins.json): a "plugins" object keyed
// "<plugin>@<marketplace>", each holding an array of install records.
const realInstalledPlugins = `{
  "version": 2,
  "plugins": {
    "rust-analyzer-lsp@claude-plugins-official": [
      {"scope": "user", "installPath": "/home/u/.claude/plugins/cache/claude-plugins-official/rust-analyzer-lsp/1.0.0", "version": "1.0.0"}
    ],
    "caveman@caveman": [
      {"scope": "user", "installPath": "/home/u/.claude/plugins/cache/caveman/caveman/0.1.0", "version": "0.1.0"}
    ]
  }
}`

// pluginSources builds Sources whose only readable file is installed_plugins.json —
// no skills dir, nothing on PATH. This is the exact machine state that used to make
// a correctly installed, actively running caveman detect as ABSENT.
func pluginSources(home, body string) Sources {
	return Sources{
		Home:       home,
		LookPath:   func(string) (string, bool) { return "", false },
		FileExists: func(string) bool { return false },
		ReadFile: func(p string) ([]byte, error) {
			if p == filepath.Join(home, ".claude", "plugins", "installed_plugins.json") {
				return []byte(body), nil
			}
			return nil, errNotFound
		},
	}
}

// GAP 1 (the caveman false-absent bug): caveman ships as a MARKETPLACE PLUGIN. With
// only the plugin installed — no skill dir, no binary — it must detect PRESENT.
func TestCavemanAsPlugin_DetectsPresent(t *testing.T) {
	srcs := pluginSources("/home/u", realInstalledPlugins)

	res := DetectTool(srcs, "caveman", SignaturesForID("caveman"))
	if !res.Present {
		t.Fatal("caveman installed as a marketplace plugin detected as ABSENT (the bug this fixes)")
	}
	if res.MatchedBy != SigPlugin {
		t.Errorf("matched_by = %q, want %q", res.MatchedBy, SigPlugin)
	}
}

// The skill-dir route still works: a user who drops caveman in as a plain skill is
// still detected (the two signatures are alternatives, not a replacement).
func TestCavemanAsSkillDir_StillDetectsPresent(t *testing.T) {
	srcs := Sources{
		Home:       "/home/u",
		LookPath:   func(string) (string, bool) { return "", false },
		FileExists: func(p string) bool { return p == filepath.Join("/home/u", ".claude", "skills", "caveman", "SKILL.md") },
		ReadFile:   func(string) ([]byte, error) { return nil, errNotFound },
	}
	res := DetectTool(srcs, "caveman", SignaturesForID("caveman"))
	if !res.Present || res.MatchedBy != SigSkillDir {
		t.Fatalf("skill-dir caveman: present=%v matched=%q, want true/skill_dir", res.Present, res.MatchedBy)
	}
}

// Absence stays honest: nothing installed ⇒ not present. And a plugin that is NOT
// caveman must never make caveman green (no substring/prefix false positives).
func TestCavemanAbsent_NoFalseGreen(t *testing.T) {
	for name, body := range map[string]string{
		"empty machine":     `{"version": 2, "plugins": {}}`,
		"other plugin only": `{"version": 2, "plugins": {"rust-analyzer-lsp@claude-plugins-official": []}}`,
		"lookalike name":    `{"version": 2, "plugins": {"caveman-pro@somewhere": []}}`,
		"malformed json":    `{"plugins": [broken`,
	} {
		t.Run(name, func(t *testing.T) {
			res := DetectTool(pluginSources("/home/u", body), "caveman", SignaturesForID("caveman"))
			if res.Present {
				t.Errorf("false green: caveman reported present from %s", name)
			}
		})
	}
}

// A plugin installed from a FORK or a renamed marketplace is still the plugin: the
// marketplace half of the "<plugin>@<marketplace>" key is a wildcard.
func TestPluginSignature_MarketplaceAgnostic(t *testing.T) {
	body := `{"plugins": {"caveman@my-private-fork": [{"scope": "user"}]}}`
	if !DetectTool(pluginSources("/home/u", body), "caveman", SignaturesForID("caveman")).Present {
		t.Error("caveman installed from a forked marketplace detected as absent")
	}
}

// Missing seams degrade to "not present", never to a panic.
func TestPluginSignature_MissingSeams(t *testing.T) {
	for name, srcs := range map[string]Sources{
		"no ReadFile": {Home: "/home/u"},
		"no Home":     {ReadFile: func(string) ([]byte, error) { return []byte(realInstalledPlugins), nil }},
	} {
		t.Run(name, func(t *testing.T) {
			if evalSignature(srcs, Signature{Kind: SigPlugin, Param: "caveman"}) {
				t.Error("a missing seam produced a present verdict")
			}
		})
	}
}

// GAP 2 (0shot-distilation, absence unproven): detect must DECLARE that it cannot
// probe this rec, with a reason — not invent a fake signature, and not let the rec
// pass as a proven absence.
func TestUnprobeable_ZeroShotIsDeclared(t *testing.T) {
	reason, ok := UnprobeableReason("0shot-distilation")
	if !ok {
		t.Fatal("0shot-distilation is not declared unprobeable — its absence is being claimed without evidence")
	}
	if !IsUnprobeable("0shot-distilation") {
		t.Error("IsUnprobeable disagrees with UnprobeableReason")
	}
	if !strings.Contains(reason, "UNKNOWN") {
		t.Errorf("reason must say the state is UNKNOWN (not absent); got %q", reason)
	}

	// A rec that IS probed must never be declared unprobeable — the table is for
	// genuine gaps, not a shortcut around writing a signature.
	for _, id := range []string{"caveman", "ponytail", "semble", "cship", "plan-arbitrage"} {
		if IsUnprobeable(id) {
			t.Errorf("%s has a real probe but is declared unprobeable", id)
		}
	}
	if _, ok := UnprobeableReason("no-such-rec"); ok {
		t.Error("an unknown id reported as declared-unprobeable")
	}
}

// errNotFound is the stub read error used by the fixtures above.
var errNotFound = errNotFoundType{}

type errNotFoundType struct{}

func (errNotFoundType) Error() string { return "not found" }
