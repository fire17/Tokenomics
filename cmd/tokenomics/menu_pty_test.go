//go:build pty

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"
)

// treeFingerprint hashes every regular file under dir (relative path + size +
// content) so a test can prove the directory is byte-for-byte unchanged after a
// run — the machine-independent form of VAL-SAFETY-001's "harness dirs
// unchanged" and VAL-MENU-DETAIL-001's "no files outside the tool's own config
// are written".
func treeFingerprint(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		data, _ := os.ReadFile(path)
		sum := sha256.Sum256(data)
		lines = append(lines, fmt.Sprintf("%s\t%d\t%s", rel, info.Size(), hex.EncodeToString(sum[:8])))
		return nil
	})
	if err != nil {
		t.Fatalf("fingerprint %s: %v", dir, err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// menuNavSession drives the built binary through a PTY: dashboard → menu →
// recommendation detail (action-options) → action placeholder text, then back
// out to the menu, then quit. It runs under a monitored temp HOME (with seeded
// harness data) and a SEPARATE XDG config dir holding a profile so the
// questionnaire is skipped. It returns the raw terminal output, the HOME path,
// and the HOME fingerprint taken right after seeding (before launch) so the
// caller can prove HOME is unchanged afterward.
func menuNavSession(t *testing.T, bin, mode string) (raw, home, beforeFingerprint string) {
	t.Helper()

	home = t.TempDir()
	// Seed read-only harness data to prove it is never mutated (AGENTS.md #1).
	claudeDir := filepath.Join(home, ".claude", "projects", "proj")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, "s.jsonl"),
		[]byte(`{"type":"assistant","message":{"model":"claude-opus-4-8","usage":{"input_tokens":10,"output_tokens":5}}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	codexDir := filepath.Join(home, ".codex", "sessions", "2026", "07", "01")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexDir, "rollout-x.jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Separate config dir (NOT under HOME) with a seeded profile → dashboard, not
	// the first-run questionnaire.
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

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 50, Cols: 200})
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

	bufLen := func() int { mu.Lock(); defer mu.Unlock(); return buf.Len() }
	snap := func() string { mu.Lock(); defer mu.Unlock(); return buf.String() }

	// waitFor blocks until the whole stripped buffer contains sub (forward nav:
	// text appears for the first time).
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
	// waitForFrom blocks until output produced AFTER offset contains sub (back
	// nav: the destination frame is re-emitted as new bytes).
	waitForFrom := func(offset int, sub string) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for {
			mu.Lock()
			full := buf.String()
			mu.Unlock()
			if offset <= len(full) && strings.Contains(ansi.Strip(full[offset:]), sub) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("[%s] timed out waiting (from offset) for %q", mode, sub)
			}
			time.Sleep(40 * time.Millisecond)
		}
	}
	send := func(s string) {
		if _, err := ptmx.Write([]byte(s)); err != nil {
			t.Fatalf("[%s] write %q: %v", mode, s, err)
		}
	}

	// Forward navigation.
	waitFor("diagnose and optimize your AI-harness") // dashboard
	send("m")                                        // → menu
	waitFor("Recommendations — biggest savings")     // menu listed
	waitFor("Plan arbitrage")                        // catalog item present
	send("j")                                        // skip the pinned rank-0 entry → focus plan-arbitrage
	send("\r")                                       // → recommendation detail (action-options)
	waitFor("View details")                          // action-options view
	send("\r")                                       // → action placeholder text
	waitFor("Overview")                              // rendered markdown (Glamour)

	// Back navigation (destination frames re-emitted after these offsets).
	off1 := bufLen()
	send("b") // action → detail
	waitForFrom(off1, "View details")
	off2 := bufLen()
	send("b") // detail → menu
	waitForFrom(off2, "Recommendations — biggest savings")

	// Clean quit.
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

// VAL-MENU-NAV-001: real-surface forward+back navigation and a clean quit in
// FULLSCREEN mode, entering and exiting the alt-screen (terminal restored).
// VAL-MENU-DETAIL-001: driving into the action view performs no install and
// writes no files outside the tool's own config (HOME unchanged).
func TestPTY_MenuNav_Fullscreen(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping PTY test in -short mode")
	}
	raw, home, before := menuNavSession(t, buildBinary(t), "--tui")

	if after := treeFingerprint(t, home); after != before {
		t.Errorf("HOME changed during navigation (harness data must be read-only / no writes outside config):\nbefore=%s\nafter =%s", before, after)
	}
	if !strings.Contains(raw, altEnter) {
		t.Errorf("--tui navigation missing alt-screen ENTER %q", altEnter)
	}
	if !strings.Contains(raw, altExit) {
		t.Errorf("--tui navigation missing alt-screen EXIT %q (terminal not restored on quit)", altExit)
	}
	// The detail placeholder carried the plan-arbitrage vision key point.
	if !strings.Contains(ansi.Strip(raw), "multi-account") {
		t.Errorf("--tui detail did not show the plan-arbitrage vision key point")
	}
}

// VAL-MENU-NAV-001: the same forward+back navigation and clean quit in INLINE
// mode, WITHOUT entering the alt-screen.
func TestPTY_MenuNav_Inline(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping PTY test in -short mode")
	}
	raw, home, before := menuNavSession(t, buildBinary(t), "--inline")

	if after := treeFingerprint(t, home); after != before {
		t.Errorf("HOME changed during inline navigation (must be read-only / no writes outside config):\nbefore=%s\nafter =%s", before, after)
	}
	if strings.Contains(raw, altEnter) {
		t.Errorf("--inline navigation must NOT enter the alt-screen %q", altEnter)
	}
	if !strings.Contains(ansi.Strip(raw), "Recommendations — biggest savings") {
		t.Error("--inline did not render the recommendations menu")
	}
}
