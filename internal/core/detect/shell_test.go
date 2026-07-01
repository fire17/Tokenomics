package detect

import "testing"

// envFunc builds a getenv closure from a map so DetectShell can be exercised
// against a fully simulated environment (AGENTS.md "Testable seams required").
// Absent keys return "", matching os.Getenv semantics.
func envFunc(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// TestDetectShell is the table-driven core: every OS × shell combination the
// heuristics distinguish, simulated via injected env + GOOS. No case touches the
// real machine, so results are identical on any host.
func TestDetectShell(t *testing.T) {
	cases := []struct {
		name   string
		goos   string
		env    map[string]string
		wantOS OSFamily
		wantSh ShellKind
		wantPS bool
	}{
		{
			name:   "macOS zsh (default login shell)",
			goos:   "darwin",
			env:    map[string]string{"SHELL": "/bin/zsh", "TERM": "xterm-256color"},
			wantOS: OSDarwin, wantSh: ShellZsh, wantPS: false,
		},
		{
			name:   "Linux bash",
			goos:   "linux",
			env:    map[string]string{"SHELL": "/usr/bin/bash", "TERM": "xterm"},
			wantOS: OSLinux, wantSh: ShellBash, wantPS: false,
		},
		{
			name:   "Linux sh",
			goos:   "linux",
			env:    map[string]string{"SHELL": "/bin/sh"},
			wantOS: OSLinux, wantSh: ShellSh, wantPS: false,
		},
		{
			name:   "macOS fish",
			goos:   "darwin",
			env:    map[string]string{"SHELL": "/opt/homebrew/bin/fish"},
			wantOS: OSDarwin, wantSh: ShellFish, wantPS: false,
		},
		{
			name:   "Windows PowerShell (env-inferred, no SHELL)",
			goos:   "windows",
			env:    map[string]string{"OS": "Windows_NT", "ComSpec": `C:\Windows\system32\cmd.exe`, "PSModulePath": `C:\Program Files\WindowsPowerShell\Modules`},
			wantOS: OSWindows, wantSh: ShellPowerShell, wantPS: true,
		},
		{
			name:   "Windows pwsh via SHELL path",
			goos:   "windows",
			env:    map[string]string{"SHELL": `C:\Program Files\PowerShell\7\pwsh.exe`, "OS": "Windows_NT"},
			wantOS: OSWindows, wantSh: ShellPwsh, wantPS: true,
		},
		{
			name:   "Explicit powershell.exe in SHELL on Windows",
			goos:   "windows",
			env:    map[string]string{"SHELL": "powershell.exe", "OS": "Windows_NT"},
			wantOS: OSWindows, wantSh: ShellPowerShell, wantPS: true,
		},
		{
			name:   "Windows cmd via explicit SHELL",
			goos:   "windows",
			env:    map[string]string{"SHELL": `C:\Windows\system32\cmd.exe`, "OS": "Windows_NT", "ComSpec": `C:\Windows\system32\cmd.exe`},
			wantOS: OSWindows, wantSh: ShellCmd, wantPS: false,
		},
		{
			name:   "Git Bash on Windows (POSIX SHELL wins over PowerShell default)",
			goos:   "windows",
			env:    map[string]string{"SHELL": "/usr/bin/bash", "TERM": "xterm", "OS": "Windows_NT", "PSModulePath": `C:\Program Files\WindowsPowerShell\Modules`},
			wantOS: OSWindows, wantSh: ShellBash, wantPS: false,
		},
		{
			name:   "Windows with only GOOS, empty env → PowerShell default",
			goos:   "windows",
			env:    map[string]string{},
			wantOS: OSWindows, wantSh: ShellPowerShell, wantPS: true,
		},
		{
			name:   "pwsh on macOS via SHELL",
			goos:   "darwin",
			env:    map[string]string{"SHELL": "/usr/local/bin/pwsh"},
			wantOS: OSDarwin, wantSh: ShellPwsh, wantPS: true,
		},
		{
			name:   "pwsh on Linux via PSModulePath (SHELL unset)",
			goos:   "linux",
			env:    map[string]string{"PSModulePath": "/opt/microsoft/powershell/7/Modules"},
			wantOS: OSLinux, wantSh: ShellPwsh, wantPS: true,
		},
		{
			name:   "Linux zsh even though PSModulePath leaked (explicit POSIX SHELL wins)",
			goos:   "linux",
			env:    map[string]string{"SHELL": "/bin/zsh", "PSModulePath": "/opt/microsoft/powershell/7/Modules"},
			wantOS: OSLinux, wantSh: ShellZsh, wantPS: false,
		},
		{
			name:   "Unrecognized POSIX shell reported verbatim (ksh)",
			goos:   "linux",
			env:    map[string]string{"SHELL": "/bin/ksh"},
			wantOS: OSLinux, wantSh: ShellKind("ksh"), wantPS: false,
		},
		{
			name:   "Non-POSIX-listed shell name passed through (nu)",
			goos:   "linux",
			env:    map[string]string{"SHELL": "/usr/bin/nu"},
			wantOS: OSLinux, wantSh: ShellKind("nu"), wantPS: false,
		},
		{
			name:   "TERM-only POSIX fallback → sh",
			goos:   "linux",
			env:    map[string]string{"TERM": "xterm-256color"},
			wantOS: OSLinux, wantSh: ShellSh, wantPS: false,
		},
		{
			name:   "Nothing to go on → unknown",
			goos:   "linux",
			env:    map[string]string{},
			wantOS: OSLinux, wantSh: ShellUnknown, wantPS: false,
		},
		{
			name:   "Unknown GOOS passed through, POSIX SHELL",
			goos:   "freebsd",
			env:    map[string]string{"SHELL": "/bin/sh"},
			wantOS: OSFamily("freebsd"), wantSh: ShellSh, wantPS: false,
		},
		{
			name:   "Empty GOOS but Windows env markers → windows",
			goos:   "",
			env:    map[string]string{"OS": "Windows_NT", "ComSpec": `C:\Windows\system32\cmd.exe`},
			wantOS: OSWindows, wantSh: ShellPowerShell, wantPS: true,
		},
		{
			name:   "Empty GOOS, no markers → unknown OS, POSIX SHELL still named",
			goos:   "",
			env:    map[string]string{"SHELL": "/bin/bash"},
			wantOS: OSUnknown, wantSh: ShellBash, wantPS: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DetectShell(envFunc(tc.env), tc.goos)
			if got.OS != tc.wantOS {
				t.Errorf("OS = %q, want %q", got.OS, tc.wantOS)
			}
			if got.Shell != tc.wantSh {
				t.Errorf("Shell = %q, want %q", got.Shell, tc.wantSh)
			}
			if got.IsPowerShell != tc.wantPS {
				t.Errorf("IsPowerShell = %v, want %v", got.IsPowerShell, tc.wantPS)
			}
		})
	}
}

// TestDetectShell_NilGetenv proves the pure function degrades to an empty
// environment instead of panicking when handed a nil lookup.
func TestDetectShell_NilGetenv(t *testing.T) {
	got := DetectShell(nil, "linux")
	if got.OS != OSLinux || got.Shell != ShellUnknown || got.IsPowerShell {
		t.Fatalf("nil getenv: got %+v, want linux/unknown/false", got)
	}
}

// TestShellInfo_IsPOSIX checks the POSIX complement across the shell families.
func TestShellInfo_IsPOSIX(t *testing.T) {
	cases := []struct {
		info ShellInfo
		want bool
	}{
		{ShellInfo{OS: OSLinux, Shell: ShellBash}, true},
		{ShellInfo{OS: OSDarwin, Shell: ShellZsh}, true},
		{ShellInfo{OS: OSWindows, Shell: ShellPowerShell, IsPowerShell: true}, false},
		{ShellInfo{OS: OSWindows, Shell: ShellCmd}, false},
		{ShellInfo{OS: OSLinux, Shell: ShellUnknown}, false},
	}
	for _, tc := range cases {
		if got := tc.info.IsPOSIX(); got != tc.want {
			t.Errorf("%s: IsPOSIX() = %v, want %v", tc.info, got, tc.want)
		}
	}
}

// TestShellInfo_String checks the log-safe summary labels each family.
func TestShellInfo_String(t *testing.T) {
	cases := map[string]ShellInfo{
		"os=darwin shell=zsh (posix)":              {OS: OSDarwin, Shell: ShellZsh},
		"os=windows shell=powershell (powershell)": {OS: OSWindows, Shell: ShellPowerShell, IsPowerShell: true},
		"os=windows shell=cmd (cmd)":               {OS: OSWindows, Shell: ShellCmd},
		"os=linux shell=unknown (unknown)":         {OS: OSLinux, Shell: ShellUnknown},
	}
	for want, info := range cases {
		if got := info.String(); got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
	}
}

// TestShellFromSources proves the Sources-seam wrapper reads env via the seam and
// tolerates a nil Getenv.
func TestShellFromSources(t *testing.T) {
	// Nil Getenv must not panic; result depends on the host's real GOOS, so we
	// only assert it produced a classified value (no panic, non-empty shell).
	if got := ShellFromSources(Sources{}); got.Shell == "" {
		t.Fatalf("ShellFromSources with nil Getenv returned empty shell: %+v", got)
	}
	// A stub Getenv naming a POSIX shell flows through.
	srcs := Sources{Getenv: func(k string) string {
		if k == "SHELL" {
			return "/bin/bash"
		}
		return ""
	}}
	if got := ShellFromSources(srcs); got.Shell != ShellBash || got.IsPowerShell {
		t.Fatalf("ShellFromSources with SHELL=bash: got %+v, want bash/false", got)
	}
}
