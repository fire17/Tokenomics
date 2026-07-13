package detect

// ---------------------------------------------------------------------------
// Unprobeable recommendations — the honest "nothing looked" state.
//
// Detection has three outcomes, not two:
//
//	probed + found     → Present=true                  (green)
//	probed + not found → Present=false, probed         (absent, PROVEN)
//	NOT probed         → Present=false, NOT probed     (UNKNOWN — absence unproven)
//
// The third case used to be indistinguishable from the second: a rec with no
// detection rule simply came out Present=false, which every consumer rendered as
// "you don't have this" — a claim nothing on disk supported. `0shot-distilation`
// is exactly that rec: it is a catalog "method" entry, and detect.Methods() only
// evaluates the three real method rules, so nothing ever looked for it.
//
// The fix is NOT to invent a probe. A fabricated signature (grep for a word in a
// transcript, say) would be a false green generator — worse than the gap. Instead
// the gap is made TYPED and visible: detect declares which recs it cannot probe,
// with the reason, and that flows into the snapshot so every consumer can say
// "unknown" instead of lying "absent".
// ---------------------------------------------------------------------------

// unprobeableTable maps a rec ID to the reason no detection probe exists for it.
// A rec belongs here ONLY when there is genuinely no reliable on-disk trace of it —
// never as a shortcut to skip writing a real signature. Removing an entry is the
// goal: it means a real probe now exists.
func unprobeableTable() map[string]string {
	return map[string]string{
		// A mock/placeholder catalog entry: nothing is shipped, nothing is installed,
		// and there is no artifact, binary, skill, MCP entry or setting that would
		// prove it is in use. Its own catalog Placeholder says detection is
		// intentionally not wired. So we say "unknown", not "absent".
		"0shot-distilation": "placeholder rec: no shipped artifact and no on-disk trace exists to probe — presence is UNKNOWN, not absent",

		// PRACTICE recs (Category "extended"): workflow habits, not artifacts. There is
		// nothing to install and therefore nothing to find. The old id-fallback signature
		// "proved" these absent by looking for executables literally named
		// `model-auto-select` and `claude-codex-deferral` — binaries nobody ever intended
		// to exist — and reported Confidence "high" on that non-answer. A real probe for
		// either would have to be USAGE-derived (is the model mix varied? is Codex work
		// present?), which is the shape of a detect.Methods rule, not a signature. Until
		// someone writes those rules, the honest answer is UNKNOWN.
		"model-auto-select":     "practice, not an artifact: picking the right model per task leaves no installable trace — a usage-derived rule (model-mix variance) would be needed to probe it. UNKNOWN, not absent",
		"claude-codex-deferral": "practice, not an artifact: deferring work to Codex workers leaves no installable trace — a usage-derived rule (Codex usage present?) would be needed to probe it. UNKNOWN, not absent",

		// Zenith registers as a PROJECT-scoped MCP server (a repo's .mcp.json), not in the
		// user-scope ~/.claude.json the MCP probe reads. Proving it absent globally would
		// mean scanning bare $HOME for .mcp.json files — forbidden (hard rule 2, macOS TCC).
		// So detection cannot see it, and says so rather than reporting a false absence.
		"zenith": "registered project-scoped (a repo's .mcp.json), which no safe global probe can see — scanning $HOME is forbidden. UNKNOWN, not absent",
	}
}

// UnprobeableReason returns why no detection probe exists for id, and whether the
// rec is declared unprobeable at all.
func UnprobeableReason(id string) (string, bool) {
	reason, ok := unprobeableTable()[id]
	return reason, ok
}

// IsUnprobeable reports whether detect has DECLARED that it cannot probe this rec.
// It is the "we know that we do not know" flag — distinct from a rec that simply
// has no rule yet by accident (which the engine also treats as unprobed, with a
// generic reason).
func IsUnprobeable(id string) bool {
	_, ok := unprobeableTable()[id]
	return ok
}

// GenericUnprobedReason is the honest reason used for a rec that no probe covered
// and that is not in the declared table — an accidental gap rather than a declared
// one. It exists so no consumer ever renders an unproven absence as a proven one.
const GenericUnprobedReason = "no detection probe exists for this rec — presence is UNKNOWN, not absent"
