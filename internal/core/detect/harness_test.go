package detect

import (
	"context"
	"errors"
	"testing"
)

// errNoFile is the shared "file absent" error the stub ReadFile returns.
var errNoFile = errors.New("no file")

// stubSources returns a Sources with every seam defaulting to a safe "absent"
// answer. Tests override individual fields to exercise specific paths without
// ever touching the real machine.
func stubSources() Sources {
	return Sources{
		Home:         "/stub/home",
		LookPath:     func(string) (string, bool) { return "", false },
		Run:          func(context.Context, string, ...string) (string, error) { return "", errors.New("no run") },
		FileExists:   func(string) bool { return false },
		ReadFile:     func(string) ([]byte, error) { return nil, errNoFile },
		Getenv:       func(string) string { return "" },
		Keychain:     func(string) (bool, error) { return false, nil },
		Account:      func() (Account, bool) { return Account{}, false },
		CodexRollout: func() (CodexRollout, bool) { return CodexRollout{}, false },
	}
}

// HARNESS-001: an empty PATH reports every harness absent without crashing.
func TestHarnesses_EmptyPATH_Absent(t *testing.T) {
	srcs := stubSources() // LookPath always misses
	got := Harnesses(context.Background(), srcs, DefaultHarnessSpecs())
	if len(got) != 2 {
		t.Fatalf("want 2 harness results, got %d", len(got))
	}
	for _, h := range got {
		if h.Present {
			t.Errorf("%s reported Present with empty PATH", h.ID)
		}
		if h.Version != "" || h.Path != "" {
			t.Errorf("%s absent but has path=%q version=%q", h.ID, h.Path, h.Version)
		}
	}
}

// HARNESS-001: a present binary is detected with its parsed version.
func TestDetectHarness_PresentWithVersion(t *testing.T) {
	srcs := stubSources()
	srcs.LookPath = func(name string) (string, bool) {
		if name == "claude" {
			return "/usr/local/bin/claude", true
		}
		return "", false
	}
	srcs.Run = func(_ context.Context, _ string, _ ...string) (string, error) {
		return "2.1.197 (Claude Code)\n", nil
	}
	got := DetectHarness(context.Background(), srcs, HarnessSpec{ID: "claude", DisplayName: "Claude Code", Binary: "claude", VersionArgs: []string{"--version"}})
	if !got.Present {
		t.Fatal("claude should be present")
	}
	if got.Path != "/usr/local/bin/claude" {
		t.Errorf("path = %q", got.Path)
	}
	if got.Version != "2.1.197" {
		t.Errorf("version = %q, want 2.1.197", got.Version)
	}
	if got.Name != "Claude Code" {
		t.Errorf("name = %q", got.Name)
	}
}

// HARNESS-001: a binary present but whose --version probe fails is still
// reported present (with an empty version), never an error/crash.
func TestDetectHarness_VersionProbeFailsButPresent(t *testing.T) {
	srcs := stubSources()
	srcs.LookPath = func(string) (string, bool) { return "/opt/codex", true }
	srcs.Run = func(context.Context, string, ...string) (string, error) {
		return "boom", errors.New("exec failed")
	}
	got := DetectHarness(context.Background(), srcs, SpecForID("codex", "Codex"))
	if !got.Present {
		t.Fatal("codex should be present even if version probe fails")
	}
	if got.Version != "" {
		t.Errorf("version = %q, want empty on probe failure", got.Version)
	}
}

func TestParseVersion(t *testing.T) {
	cases := map[string]string{
		"2.1.197 (Claude Code)":      "2.1.197",
		"codex-cli 0.129.0-alpha.15": "0.129.0-alpha.15",
		"claude 1.2":                 "1.2",
		"v0.129.0-alpha.15\n":        "0.129.0-alpha.15",
		"no version here":            "",
		"":                           "",
	}
	for in, want := range cases {
		if got := ParseVersion(in); got != want {
			t.Errorf("ParseVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

// SpecForID falls back to a sane default (binary==id, `--version`) for an
// unknown harness so extensibility needs no table edit.
func TestSpecForID_DefaultForUnknown(t *testing.T) {
	s := SpecForID("opencode", "")
	if s.Binary != "opencode" || len(s.VersionArgs) != 1 || s.VersionArgs[0] != "--version" {
		t.Errorf("unexpected default spec: %+v", s)
	}
	if s.DisplayName != "opencode" {
		t.Errorf("display name = %q, want id fallback", s.DisplayName)
	}
}
