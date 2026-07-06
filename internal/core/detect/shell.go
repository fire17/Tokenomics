package detect

// shell.go implements shell + OS-family detection (mission task #33, CORE only).
//
// It answers one narrow, presentation-free question: "what shell and OS family
// is Tokenomics currently running under, and is that shell PowerShell?" The
// motivating distinction is Windows PowerShell (pwsh / powershell) vs. the POSIX
// shells (bash / zsh / sh on Linux and macOS), because command snippets and any
// downstream shell-facing text must be quoted differently for the two families.
//
// This file deliberately does NOT render, format for a user, or emit any
// "shame"/advice message — that is the TUI track's job. It only classifies, and
// returns a small JSON-serializable struct the presentation layer can consume.
//
// Architecture (AGENTS.md hard rule #2 / VAL-ARCH-001): this is a core engine
// file and imports only the standard library — never a presentation/TUI package.
//
// Testability (AGENTS.md "Testable seams required"): the real work lives in the
// pure function DetectShell(getenv, goos), whose only inputs are an environment
// lookup and runtime.GOOS. Both are injected, so every OS/shell combination can
// be simulated deterministically in a table test with no reliance on the host
// the test happens to run on. CurrentShell / ShellFromSources are thin wrappers
// that feed the real environment into that pure core.

import (
	"fmt"
	"os"
	"runtime"
	"strings"
)

// OSFamily is the operating-system family relevant to shell scripting. It is a
// stable string enum (JSON-friendly); unknown GOOS values are passed through
// verbatim (e.g. "freebsd") rather than being flattened to "unknown".
type OSFamily string

const (
	// OSWindows is the Windows OS family.
	OSWindows OSFamily = "windows"
	// OSDarwin is the macOS (Darwin) OS family.
	OSDarwin OSFamily = "darwin"
	// OSLinux is the Linux OS family.
	OSLinux OSFamily = "linux"
	// OSUnknown means the OS family could not be determined.
	OSUnknown OSFamily = "unknown"
)

// ShellKind names the detected shell. It is a string enum so it serializes
// cleanly and so an unrecognized-but-named shell can be reported verbatim.
type ShellKind string

const (
	// ShellPwsh is cross-platform PowerShell 7+ (the `pwsh` binary).
	ShellPwsh ShellKind = "pwsh"
	// ShellPowerShell is Windows' built-in Windows PowerShell (or the generic
	// "it's PowerShell but we only inferred it from the environment").
	ShellPowerShell ShellKind = "powershell"

	// ShellCmd is the Windows legacy command interpreter (cmd.exe).
	ShellCmd ShellKind = "cmd"

	// ShellBash is the POSIX bash shell.
	ShellBash ShellKind = "bash"
	// ShellZsh is the POSIX zsh shell.
	ShellZsh ShellKind = "zsh"
	// ShellSh is the POSIX sh shell.
	ShellSh ShellKind = "sh"
	// ShellFish is the fish shell.
	ShellFish ShellKind = "fish"

	// ShellUnknown means no signal was strong enough to name a shell.
	ShellUnknown ShellKind = "unknown"
)

// ShellInfo is the detection result: the OS family, the detected shell, and the
// single derived flag callers care about most — whether that shell is
// PowerShell (which changes quoting/escaping rules). It is intentionally small
// and JSON-serializable so it can fold directly into the core snapshot.
type ShellInfo struct {
	OS           OSFamily  `json:"os"`
	Shell        ShellKind `json:"shell"`
	IsPowerShell bool      `json:"isPowerShell"`
}

// IsPOSIX reports whether the detected shell is a POSIX-family (non-PowerShell,
// non-cmd) shell. It is the natural complement callers use when branching
// between PowerShell and POSIX quoting.
func (s ShellInfo) IsPOSIX() bool {
	return !s.IsPowerShell && s.Shell != ShellCmd && s.Shell != ShellUnknown
}

// String renders a compact, log-safe summary (no secrets, no env values).
func (s ShellInfo) String() string {
	family := "posix"
	switch {
	case s.IsPowerShell:
		family = "powershell"
	case s.Shell == ShellCmd:
		family = "cmd"
	case s.Shell == ShellUnknown:
		family = "unknown"
	}
	return fmt.Sprintf("os=%s shell=%s (%s)", s.OS, s.Shell, family)
}

// CurrentShell detects the shell/OS of the running process from the real
// environment and runtime.GOOS. It is the convenience entry point for
// production code; tests should call DetectShell with a simulated environment.
func CurrentShell() ShellInfo {
	return DetectShell(os.Getenv, runtime.GOOS)
}

// ShellFromSources detects the shell/OS using the package's injectable Sources
// seam (its Getenv) plus runtime.GOOS, so callers already threading Sources can
// reuse the same environment view. A nil Getenv degrades to an empty
// environment (never panics).
func ShellFromSources(srcs Sources) ShellInfo {
	getenv := srcs.Getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	return DetectShell(getenv, runtime.GOOS)
}

// DetectShell is the pure, fully-injectable core. Given an environment lookup
// (getenv) and a GOOS value it classifies the shell and OS family with no I/O
// and no global state, so every case is reproducible in a table test.
//
// Heuristics, in priority order:
//
//  1. SHELL naming pwsh/powershell → PowerShell, on any OS (decisive).
//  2. SHELL naming a recognized POSIX shell → that shell (this is the bash/zsh
//     case on Linux/macOS and the Git-Bash / WSL case launched under Windows).
//  3. SHELL naming cmd → cmd.
//  4. No decisive SHELL, but OS is Windows → assume PowerShell. On Windows
//     PSModulePath is a machine-wide variable present in *every* shell, so it
//     cannot separate cmd from PowerShell; PowerShell is both the modern default
//     and the conservative assumption for quoting. Callers needing cmd expose it
//     via SHELL.
//  5. No decisive SHELL, non-Windows, but PSModulePath is set → pwsh. Off
//     Windows PSModulePath is populated only by a running PowerShell, so here it
//     IS authoritative.
//  6. Any other named-but-unrecognized SHELL → reported verbatim (non-PowerShell).
//  7. A POSIX terminal (TERM set) with no SHELL → default to sh.
//  8. Otherwise → unknown.
func DetectShell(getenv func(string) string, goos string) ShellInfo {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}

	shellEnv := getenv("SHELL")
	psModule := strings.TrimSpace(getenv("PSModulePath"))
	osEnv := strings.TrimSpace(getenv("OS"))
	comSpec := strings.TrimSpace(getenv("ComSpec"))
	term := strings.TrimSpace(getenv("TERM"))

	info := ShellInfo{OS: osFamily(goos, osEnv, comSpec)}
	name := normShell(shellEnv)

	// 1. Explicit PowerShell binary in SHELL is decisive on any OS.
	if name == ShellPwsh || name == ShellPowerShell {
		info.Shell = name
		info.IsPowerShell = true
		return info
	}
	// 2. Explicit recognized POSIX shell in SHELL wins next.
	if isPOSIXShell(name) {
		info.Shell = name
		return info
	}
	// 3. Explicit cmd in SHELL.
	if name == ShellCmd {
		info.Shell = ShellCmd
		return info
	}

	// 4. No decisive SHELL name — fall back to OS + PowerShell signals.
	if info.OS == OSWindows {
		info.Shell = ShellPowerShell
		info.IsPowerShell = true
		return info
	}

	// Non-Windows without a recognized SHELL.
	// 5. PSModulePath here is set only by a running pwsh, so it is authoritative.
	if psModule != "" {
		info.Shell = ShellPwsh
		info.IsPowerShell = true
		return info
	}
	// 6. Some other named shell (ksh/tcsh/nu/…) we don't special-case: report it
	//    verbatim as a non-PowerShell shell.
	if name != "" {
		info.Shell = name
		return info
	}
	// 7. A POSIX terminal with no SHELL → default to /bin/sh.
	if term != "" {
		info.Shell = ShellSh
		return info
	}
	// 8. Nothing to go on.
	info.Shell = ShellUnknown
	return info
}

// osFamily classifies the OS. GOOS is authoritative when recognized; unknown
// GOOS values are passed through verbatim (POSIX-like). When GOOS is empty
// (pure env-only simulation), the Windows environment markers OS==Windows_NT and
// ComSpec are used as a fallback so those variables are still honored.
func osFamily(goos, osEnv, comSpec string) OSFamily {
	switch goos {
	case "windows":
		return OSWindows
	case "darwin":
		return OSDarwin
	case "linux":
		return OSLinux
	case "":
		if osEnv == "Windows_NT" || comSpec != "" {
			return OSWindows
		}
		return OSUnknown
	default:
		return OSFamily(goos) // freebsd/openbsd/netbsd/… — keep the real name
	}
}

// normShell reduces a SHELL/COMSPEC-style path to a bare, lower-cased shell name:
// it strips any directory (handling both / and \ so a Windows path parses on any
// host), drops a trailing .exe, and lower-cases the result. It returns "" for an
// empty/whitespace input.
func normShell(raw string) ShellKind {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if i := strings.LastIndexAny(raw, `/\`); i >= 0 {
		raw = raw[i+1:]
	}
	raw = strings.ToLower(strings.TrimSpace(raw))
	raw = strings.TrimSuffix(raw, ".exe")
	return ShellKind(raw)
}

// posixShells is the set of recognized Unix/POSIX-family (non-PowerShell,
// non-cmd) shell names. Membership means "definitely not PowerShell".
var posixShells = map[ShellKind]bool{
	ShellBash: true,
	ShellZsh:  true,
	ShellSh:   true,
	ShellFish: true,
	"dash":    true,
	"ksh":     true,
	"mksh":    true,
	"ash":     true,
	"tcsh":    true,
	"csh":     true,
	"busybox": true,
}

// isPOSIXShell reports whether name is a recognized POSIX-family shell.
func isPOSIXShell(name ShellKind) bool {
	return posixShells[name]
}
