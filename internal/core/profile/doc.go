// Package profile defines the user preferences the first-run questionnaire
// collects and the load/save policy for the tool's own profile file.
//
// The profile persists ONLY under the tool's config dir
// (~/.config/tokenomics or $XDG_CONFIG_HOME/tokenomics) — never into a harness
// data directory. All writes route through the safeio guard so that invariant
// is structural (AGENTS.md hard rule #1, VAL-SAFETY-001). No credential/secret
// VALUES are ever stored: only auth MODE labels ("oauth"/"api"/"unknown") and
// plan tier names.
//
// This is a core engine package (VAL-ARCH-001): it imports only the standard
// library and core safeio, never a presentation/TUI package. The Charm
// questionnaire (presentation) depends on this; the reverse never happens.
package profile
