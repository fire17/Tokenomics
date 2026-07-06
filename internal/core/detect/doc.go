// Package detect implements harness/tool/auth/plan detection for the Tokenomics
// core engine (mission-001 M3). It answers four questions about the current
// machine, all read-only and secret-safe (AGENTS.md hard rules #1 and #6):
//
//   - which AI harnesses are installed, at what path and version (HARNESS-001);
//   - which recommendation-catalog tools are present, via each tool's documented
//     signature, plus the method-item presence RULES (TOOL-001);
//   - the auth mode (OAuth vs API) per harness, degrading to "unknown" when a
//     credential source is blocked, never printing a secret VALUE (AUTH-001);
//   - the plan/account tier per harness, with a manual-fallback signal when the
//     Claude plan is undetectable (PLAN-001).
//
// Every external input the detectors touch — PATH lookup, command execution,
// file existence/contents, environment, the macOS Keychain probe, the Claude
// account source, and the Codex rollout source — is routed through the Sources
// seam so positive paths, green-state toggling, and the blocked/empty paths can
// be proven deterministically with injected stubs (AGENTS.md "Testable seams
// required"), not only against live machine state.
//
// This is a core engine package (VAL-ARCH-001): it imports only the standard
// library and the core safeio package, never a presentation/TUI package.
package detect
