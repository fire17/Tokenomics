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

// TestPTY_Projection_SpaceSelect drives the built binary through a real PTY and
// proves the feel-test priority feature end to end on the actual surface: the new
// tagline, the menu showing ×40.0 for plan-arbitrage, and space-to-select two
// (always-not-active) extended recs surfacing the color-distinct Projection panel
// with the compounding formula ("= ×N", exact value unit-tested in internal/tui —
// derived from the catalog, so recalibrations don't stale this) and a mock submit. It also
// proves the seeded HOME (read-only harness data) is unchanged (VAL-SAFETY-001).
func TestPTY_Projection_SpaceSelect(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping PTY test in -short mode")
	}
	bin := buildBinary(t)

	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude", "projects", "proj")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Seed some real usage so the multiplier engine is past its zero-usage gate.
	if err := os.WriteFile(filepath.Join(claudeDir, "s.jsonl"),
		[]byte(`{"type":"assistant","message":{"model":"claude-opus-4-8","usage":{"input_tokens":100000,"output_tokens":50000}}}`+"\n"), 0o644); err != nil {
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

	before := treeFingerprint(t, home)

	cmd := exec.Command(bin, "--tui")
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+xdg, "TERM=xterm-256color")

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 55, Cols: 220})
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
				t.Fatalf("timed out waiting for %q; got:\n%s", sub, ansi.Strip(snap()))
			}
			time.Sleep(40 * time.Millisecond)
		}
	}
	send := func(s string) {
		if _, err := ptmx.Write([]byte(s)); err != nil {
			t.Fatalf("write %q: %v", s, err)
		}
	}

	// New tagline on the dashboard.
	waitFor("diagnose and optimize your AI-harness")
	send("m")
	waitFor("Recommendations — biggest savings")
	// Menu shows the calibrated ×40.0 for plan-arbitrage.
	waitFor("Plan arbitrage")
	waitFor("×40.0")

	// Jump to the last row (claude-codex-deferral, extended → never detected
	// active), select it, move up to model-auto-select, select it.
	send("G")
	time.Sleep(150 * time.Millisecond)
	send(" ")      // select claude-codex-deferral
	send("\x1b[A") // cursor up → model-auto-select
	time.Sleep(150 * time.Millisecond)
	send(" ") // select model-auto-select

	// The color-distinct Projection panel appears with a compounding formula. The
	// EXACT compounded × is unit-tested in internal/tui (derived from the catalog);
	// here we only assert the panel + a "= ×N" formula render on the real binary, so
	// this stays green when catalog multipliers are recalibrated.
	waitFor("Projection")
	waitFor("= ×")

	// Submit is a mock.
	send("s")
	waitFor("mock")

	send("q")
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("program did not exit after quit")
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("non-clean exit after quit: %v", err)
	}

	raw := snap()
	if !strings.Contains(raw, altEnter) || !strings.Contains(raw, altExit) {
		t.Errorf("--tui projection run missing alt-screen enter/exit codes")
	}
	if after := treeFingerprint(t, home); after != before {
		t.Errorf("HOME changed during projection run (harness data must be read-only):\nbefore=%s\nafter =%s", before, after)
	}
}
