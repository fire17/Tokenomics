//go:build pty

package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"
)

// Alt-screen enter/exit sequences the dual-mode contract keys on
// (VAL-UI-MODE-001).
const (
	altEnter = "\x1b[?1049h"
	altExit  = "\x1b[?1049l"
)

// fixedNow is the deterministic clock the real-binary PTY suite pins via the
// TOKENOMICS_NOW seam (VAL-TEST-011): every enroll→report frame is measured at
// the same instant so relative-time output never drifts run-to-run.
const fixedNow = "2026-07-01T12:00:00Z"

// ptyEnv returns the pinned environment every real-binary PTY run uses: isolated
// HOME + XDG (so the tool reads FIXTURE roots under HOME, never live
// ~/.claude/~/.codex), a TERM for the TUI, and a fixed Now. Combined with the
// forced --dev=false arg in runPTY/drivePTY this is the root-cause determinism
// fix (ADR-Q8) — no blind -count retries.
func ptyEnv(home, xdg string) []string {
	return append(
		os.Environ(),
		"HOME="+home,
		"XDG_CONFIG_HOME="+xdg,
		"TERM=xterm-256color",
		"TOKENOMICS_NOW="+fixedNow,
	)
}

var (
	buildOnce sync.Once
	builtBin  string
	buildErr  error
)

// buildBinary builds the tokenomics binary once for the PTY tests.
func buildBinary(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "tokbin")
		if err != nil {
			buildErr = err
			return
		}
		builtBin = filepath.Join(dir, "tokenomics")
		cmd := exec.Command("go", "build", "-o", builtBin, ".")
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("build: %v\n%s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return builtBin
}

// runPTY runs the binary attached to a pseudo-terminal under an empty temp HOME
// (fast + a first-run/empty state), waits until the dashboard has rendered,
// sends 'q' to quit, and returns the full raw terminal output.
func runPTY(t *testing.T, bin string, args ...string) string {
	t.Helper()
	// Force --dev=false: kills the live-dir read and the syscall.Exec re-exec that
	// made the PTY suite non-deterministic (ADR-Q2/Q8, VAL-TEST-011).
	cmd := exec.Command(bin, append([]string{"--dev=false"}, args...)...)
	// These dual-mode tests target the DASHBOARD (a returning-user surface), so
	// seed a profile under an isolated config dir: with a profile present the
	// first-run questionnaire is skipped (VAL-QA-FLOW-001) and the dashboard is
	// what renders. HOME + XDG_CONFIG_HOME point at temp dirs so no real harness
	// data or ~/.config is touched.
	home := t.TempDir()
	xdg := t.TempDir()
	cfgDir := filepath.Join(xdg, "tokenomics")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("seed config dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "profile.json"), []byte(`{"schema_version":"1","first_run_card_seen":true}`), 0o600); err != nil {
		t.Fatalf("seed profile: %v", err)
	}
	cmd.Env = ptyEnv(home, xdg)

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 40, Cols: 120})
	if err != nil {
		t.Fatalf("pty start: %v", err)
	}
	defer func() { _ = ptmx.Close() }()

	var mu sync.Mutex
	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := ptmx.Read(b)
			if n > 0 {
				mu.Lock()
				buf.Write(b[:n])
				mu.Unlock()
			}
			if err != nil {
				break
			}
		}
		close(done)
	}()

	snapshot := func() string {
		mu.Lock()
		defer mu.Unlock()
		return buf.String()
	}

	// Wait until the dashboard's subtitle has rendered before quitting.
	deadline := time.Now().Add(15 * time.Second)
	for {
		if strings.Contains(ansi.Strip(snapshot()), "diagnose and optimize your AI-harness") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for dashboard render; got:\n%s", ansi.Strip(snapshot()))
		}
		time.Sleep(50 * time.Millisecond)
	}

	if _, err := ptmx.Write([]byte("q")); err != nil {
		t.Fatalf("write quit: %v", err)
	}

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for program to exit after quit")
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("process exit error (expected clean exit on quit): %v", err)
	}
	return snapshot()
}

// VAL-UI-MODE-001: --tui enters the alt-screen (ESC[?1049h) and exits it on quit
// (ESC[?1049l), and renders the dashboard.
func TestPTY_TUIMode_EntersAltScreen(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping PTY test in -short mode")
	}
	out := runPTY(t, buildBinary(t), "--tui")
	if !strings.Contains(out, altEnter) {
		t.Errorf("--tui output missing alt-screen ENTER %q", altEnter)
	}
	if !strings.Contains(out, altExit) {
		t.Errorf("--tui output missing alt-screen EXIT %q on quit", altExit)
	}
	if !strings.Contains(ansi.Strip(out), "diagnose and optimize your AI-harness") {
		t.Error("--tui did not render the dashboard")
	}
}

// VAL-UI-MODE-001: --inline renders the dashboard WITHOUT entering the
// alt-screen (no ESC[?1049h).
func TestPTY_InlineMode_NoAltScreen(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping PTY test in -short mode")
	}
	out := runPTY(t, buildBinary(t), "--inline")
	if strings.Contains(out, altEnter) {
		t.Errorf("--inline output must NOT contain alt-screen ENTER %q", altEnter)
	}
	if !strings.Contains(ansi.Strip(out), "diagnose and optimize your AI-harness") {
		t.Error("--inline did not render the dashboard")
	}
}

// VAL-UI-EMPTY-001: pointed at an empty HOME with non-interactive output, the
// dashboard renders a graceful empty/first-run state and exits 0 — no crash,
// no NaN/garbage.
func TestEmptyHome_PlainGraceful(t *testing.T) {
	cmd := exec.Command(buildBinary(t), "--dev=false") // piped stdout → non-TTY → static plain mode
	cmd.Env = ptyEnv(t.TempDir(), t.TempDir())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("expected clean exit, got %v\n%s", err, out)
	}
	s := ansi.Strip(string(out))
	if strings.Contains(s, "NaN") || strings.Contains(s, "+Inf") {
		t.Errorf("empty home produced NaN/Inf:\n%s", s)
	}
	if !strings.Contains(s, "no usage recorded yet") {
		t.Errorf("expected a friendly empty-usage state, got:\n%s", s)
	}
}
