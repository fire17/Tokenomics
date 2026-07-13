package install

import (
	"fmt"
	"regexp"
	"strings"
)

// ---------------------------------------------------------------------------
// Merge safety (LANE-P2C's hazard #2, board #14/#17).
//
// "needs-ordering" hides TWO hazards, and only one of them is a race:
//
//	1. LOST-UPDATE RACE — two concurrent read-modify-writes interleave and one is
//	   dropped. Serialization fixes it. Locally the executor's per-machine flock
//	   (cmd/tokenomics/apply_exec.go) already holds this.
//	2. NON-MERGING WRITE — an install that OVERWRITES a shared container instead of
//	   merging into it. NO LOCK HELPS. Serialize a truncating writer perfectly and the
//	   second install still destroys the first rec's entry.
//
// So "serialized ⇒ both land" is only true GIVEN every installer merges — an
// assumption about every spec's commands that nothing was checking. This file checks
// it, statically, before a plan is ever built: a step that declares a write to a
// SHARED container must not use a truncating shell construct. A sandbox run (P2b) can
// only catch a non-merging writer AFTER it eats someone's config; this catches the
// class at authoring time, for free.
//
// It is deliberately CONSERVATIVE about what it rejects (a false reject blocks a
// legitimate spec) and honest about what it cannot see: a truncating write buried in a
// script the command fetches and runs is invisible here. This narrows the class; the
// sandbox coexist probe still proves it.
// ---------------------------------------------------------------------------

// sharedContainers are harness files that hold entries for MANY recs at once. A write
// to one of these is a write to other recs' data, so it must merge, never truncate.
// A file NOT in this list (a rec's own skill dir, say) is that rec's to overwrite.
func sharedContainers() map[string]string {
	return map[string]string{
		"~/.claude.json":                            "the harness's global config — holds every MCP server entry",
		"~/.mcp.json":                               "project-local MCP server entries",
		".mcp.json":                                 "project-local MCP server entries",
		"~/.claude/settings.json":                   "harness settings — holds statusLine, hooks, permissions",
		"~/.claude/plugins/installed_plugins.json":  "every installed plugin",
		"~/.claude/plugins/known_marketplaces.json": "every registered plugin marketplace",
	}
}

// IsSharedContainer reports whether path is a multi-rec harness container, and why it
// matters. Exported so a sandbox/authoring tool can ask the same question.
func IsSharedContainer(path string) (why string, ok bool) {
	why, ok = sharedContainers()[strings.TrimSpace(path)]
	return why, ok
}

// truncatingRedirect matches a shell redirect that TRUNCATES its target: `> file`, but
// never `>> file` (append). The negative lookbehind Go's regexp lacks is emulated by
// requiring a non-'>' character (or start of string) before the '>'.
var truncatingRedirect = regexp.MustCompile(`(^|[^>])>\s*"?'?([^\s;&|"']+)`)

// clobberingCommands are commands whose LAST argument is a destination they overwrite
// wholesale. Copying a file over a shared container truncates it just as surely as `>`.
var clobberingCommands = []string{"cp ", "mv ", "install ", "ln -sf ", "ln -s "}

// checkMergeSafety rejects a step that declares a write to a shared container while its
// command uses a construct that would OVERWRITE that container instead of merging into
// it. The remedy is not "install later" — ordering cannot save a truncating writer — it
// is a merging command (`claude mcp add`, `claude plugin install`, a jq read-modify-write).
func checkMergeSafety(recID string, st Step) error {
	for _, e := range st.Effects {
		if e.Op == OpRead {
			continue // a probe cannot clobber anything
		}
		why, shared := IsSharedContainer(e.Path)
		if !shared {
			continue
		}
		if bad, found := truncatingWriteTo(st.Command, e.Path); found {
			return fmt.Errorf(
				"install %q: step %q declares a write to the SHARED container %s (%s) but its command %s — "+
					"that OVERWRITES every other rec's entry, and serializing the installs cannot save it. "+
					"Use a merging command (e.g. `claude mcp add`, `claude plugin install`, or a jq read-modify-write)",
				recID, st.ID, e.Path, why, bad)
		}
	}
	return nil
}

// truncatingWriteTo reports whether command clobbers path wholesale, and names the
// construct it found. It looks for: a truncating `>` redirect into path; `tee path`
// without `-a` (tee truncates by default); and a clobbering command (cp/mv/install/ln)
// whose destination is path.
func truncatingWriteTo(command, path string) (what string, found bool) {
	cmd := strings.TrimSpace(command)
	if !strings.Contains(cmd, path) {
		return "", false // it does not name the file at all; the effect is declared via a tool
	}

	for _, m := range truncatingRedirect.FindAllStringSubmatch(cmd, -1) {
		if strings.TrimSpace(m[2]) == path {
			return "redirects over it with `>` (truncating)", true
		}
	}

	// tee truncates unless -a/--append is given.
	for _, seg := range strings.Split(cmd, "|") {
		f := strings.Fields(seg)
		if len(f) == 0 || f[0] != "tee" {
			continue
		}
		appends := false
		for _, tok := range f[1:] {
			if tok == "-a" || tok == "--append" {
				appends = true
			}
		}
		if !appends && containsToken(f[1:], path) {
			return "pipes into `tee` without -a (truncating)", true
		}
	}

	for _, c := range clobberingCommands {
		i := strings.Index(cmd, c)
		if i < 0 {
			continue
		}
		// The destination is the last argument of that command segment.
		seg := cmd[i:]
		if cut := strings.IndexAny(seg, ";&|\n"); cut >= 0 {
			seg = seg[:cut]
		}
		f := strings.Fields(seg)
		if len(f) >= 2 && strings.Trim(f[len(f)-1], `"'`) == path {
			return "copies/moves over it with `" + strings.TrimSpace(c) + "` (truncating)", true
		}
	}
	return "", false
}

// containsToken reports whether any token equals want (quotes stripped).
func containsToken(tokens []string, want string) bool {
	for _, t := range tokens {
		if strings.Trim(t, `"'`) == want {
			return true
		}
	}
	return false
}
