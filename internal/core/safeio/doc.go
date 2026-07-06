// Package safeio centralizes the filesystem policy from AGENTS.md hard rule #1:
// harness data (~/.claude, ~/.codex, cship config) is READ-ONLY, and the
// tool's own writes go ONLY under its config dir (~/.config/tokenomics or
// $XDG_CONFIG_HOME/tokenomics). Routing all reads/writes through this package
// keeps that invariant auditable and prevents an accidental write into a
// harness directory.
//
// This is a core engine package (VAL-ARCH-001): standard library only, never a
// presentation/TUI package.
package safeio
