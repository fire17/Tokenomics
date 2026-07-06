//go:build pty

package main

import (
	"bytes"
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

// compareSession drives the built binary through a PTY into the side-by-side
// comparison view: dashboard → compare (c) → add a mock (a) → add an all-on max
// mock (A), then quit. It runs under a monitored temp HOME (seeded read-only
// harness data so usage is non-zero) and a separate XDG config dir holding a
// profile so the questionnaire is skipped. Returns the raw output, the HOME path,
// and the pre-launch HOME fingerprint so the caller can prove HOME is unchanged.
func compareSession(t *testing.T, bin, mode string) (raw, home, beforeFingerprint string) {
	t.Helper()

	home = t.TempDir()
	// Seed read-only harness data (proves it is never mutated + gives non-zero
	// usage so the multipliers are past the engine's zero-usage baseline gate).
	claudeDir := filepath.Join(home, ".claude", "projects", "proj")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, "s.jsonl"),
		[]byte(`{"type":"assistant","message":{"model":"claude-opus-4-8","usage":{"input_tokens":1000,"output_tokens":500}}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	xdg := t.TempDir()
	cfgDir := filepath.Join(xdg, "tokenomics")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "profile.json"), []byte(`{"schema_version":"1","first_run_card_seen":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	beforeFingerprint = treeFingerprint(t, home)

	cmd := exec.Command(bin, mode)
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+xdg, "TERM=xterm-256color")

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 50, Cols: 220})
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

	snap := func() string { mu.Lock(); defer mu.Unlock(); return buf.String() }
	waitFor := func(sub string) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for {
			if strings.Contains(ansi.Strip(snap()), sub) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("[%s] timed out waiting for %q; got:\n%s", mode, sub, ansi.Strip(snap()))
			}
			time.Sleep(40 * time.Millisecond)
		}
	}
	send := func(s string) {
		if _, err := ptmx.Write([]byte(s)); err != nil {
			t.Fatalf("[%s] write %q: %v", mode, s, err)
		}
	}

	waitFor("diagnose and optimize your AI-harness") // dashboard
	send("c")                                        // → comparison view
	waitFor("Compare tokenomics")                    // compare view header
	waitFor("0 optimizations")                       // baseline column
	waitFor("CURRENT")                               // detected-active column
	waitFor("×1.00")                                 // the 0 column is the ×1 baseline
	send("a")                                        // add a mock column
	waitFor("mock 2")                                // reflow: new mock appears
	send("A")                                        // add an all-on (max) mock column
	waitFor("all-on (max)")                          // reflow: max column appears

	send("q")
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("[%s] program did not exit after quit", mode)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("[%s] non-clean exit after quit: %v", mode, err)
	}
	return snap(), home, beforeFingerprint
}

// VAL-COMPARE-001/003 (real surface, fullscreen): the comparison view renders the
// three default columns (0 / CURRENT / mock) with the 0 column at ×1, mock columns
// can be added (layout reflows), and the alt-screen is entered and cleanly exited.
// The comparison view writes nothing outside the tool's own config (HOME
// unchanged), proving it does no install/enable and reads harness data read-only.
func TestPTY_Compare_Fullscreen(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping PTY test in -short mode")
	}
	raw, home, before := compareSession(t, buildBinary(t), "--tui")

	if after := treeFingerprint(t, home); after != before {
		t.Errorf("HOME changed during comparison view (must be read-only / no writes outside config):\nbefore=%s\nafter =%s", before, after)
	}
	if !strings.Contains(raw, altEnter) {
		t.Errorf("--tui comparison view missing alt-screen ENTER %q", altEnter)
	}
	if !strings.Contains(raw, altExit) {
		t.Errorf("--tui comparison view missing alt-screen EXIT %q (terminal not restored on quit)", altExit)
	}
	stripped := ansi.Strip(raw)
	for _, want := range []string{"Compare tokenomics", "0 optimizations", "CURRENT", "mock 1", "mock 2", "all-on (max)", "×1.00"} {
		if !strings.Contains(stripped, want) {
			t.Errorf("--tui comparison view missing %q", want)
		}
	}
}

// VAL-COMPARE-001 (real surface, inline): the same comparison view renders inline
// WITHOUT entering the alt-screen.
func TestPTY_Compare_Inline(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping PTY test in -short mode")
	}
	raw, home, before := compareSession(t, buildBinary(t), "--inline")

	if after := treeFingerprint(t, home); after != before {
		t.Errorf("HOME changed during inline comparison view:\nbefore=%s\nafter =%s", before, after)
	}
	if strings.Contains(raw, altEnter) {
		t.Errorf("--inline comparison view must NOT enter the alt-screen %q", altEnter)
	}
	stripped := ansi.Strip(raw)
	for _, want := range []string{"Compare tokenomics", "0 optimizations", "CURRENT", "×1.00"} {
		if !strings.Contains(stripped, want) {
			t.Errorf("--inline comparison view missing %q", want)
		}
	}
}
