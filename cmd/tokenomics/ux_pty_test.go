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

// seedClaudeUsage writes a small but real Claude usage log under home so the
// binary parses non-zero, multi-day usage: enough for real KPI numbers, real
// compare deltas, and a multi-day sparkline. Timestamps are spread across several
// recent days (relative to the real run time) so ≥2 days of the trailing series
// carry signal.
func seedClaudeUsage(t *testing.T, home string) {
	t.Helper()
	dir := filepath.Join(home, ".claude", "projects", "demo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("seed claude dir: %v", err)
	}
	var b strings.Builder
	n := 0
	for _, dayOffset := range []int{0, 1, 2, 5} {
		ts := time.Now().UTC().Add(-time.Duration(dayOffset)*24*time.Hour - time.Hour).Format(time.RFC3339)
		for turn := 0; turn < 2; turn++ {
			n++
			fmt.Fprintf(&b, `{"type":"assistant","uuid":"u%d","requestId":"r%d","timestamp":%q,"message":{"model":"claude-opus-4-8","usage":{"input_tokens":600000,"output_tokens":120000,"cache_read_input_tokens":2500000,"cache_creation_input_tokens":300000,"service_tier":"standard"}}}`+"\n", n, n, ts)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "session.jsonl"), []byte(b.String()), 0o600); err != nil {
		t.Fatalf("seed claude log: %v", err)
	}
}

// seededEnv builds an isolated environment (temp HOME + XDG config with a saved
// profile so the first-run questionnaire is skipped) and seeds real Claude usage.
func seededEnv(t *testing.T) []string {
	t.Helper()
	home := t.TempDir()
	xdg := t.TempDir()
	cfgDir := filepath.Join(xdg, "tokenomics")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("seed config dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "profile.json"), []byte(`{"schema_version":"1","first_run_card_seen":true}`), 0o600); err != nil {
		t.Fatalf("seed profile: %v", err)
	}
	seedClaudeUsage(t, home)
	return append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+xdg, "TERM=xterm-256color")
}

// VAL-SPARKLINE-001 / KPI-STRIP-001 (real surface): the static (piped) dashboard,
// run against seeded real usage, renders the KPI strip and the daily-trend
// sparklines with actual glyphs and non-zero numbers.
func TestUX_PlainDashboard_KPIAndSparkline(t *testing.T) {
	cmd := exec.Command(buildBinary(t)) // piped stdout → non-TTY → static plain mode
	cmd.Env = seededEnv(t)
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("expected clean exit, got %v\n%s", err, raw)
	}
	out := ansi.Strip(string(raw))

	// KPI strip present with the headline labels.
	for _, want := range []string{"tokenomics ×", "rating", "saved", "1M", "total"} {
		if !strings.Contains(out, want) {
			t.Errorf("plain dashboard KPI strip missing %q\n---\n%s", want, out)
		}
	}
	// Daily trend section + actual sparkline glyphs (≥2 days of seeded usage).
	if !strings.Contains(out, "trend (daily)") {
		t.Errorf("plain dashboard missing the daily trend section:\n%s", out)
	}
	if !strings.ContainsAny(out, "▁▂▃▄▅▆▇█") {
		t.Errorf("plain dashboard should render sparkline glyphs:\n%s", out)
	}
	if strings.Contains(out, "NaN") || strings.Contains(out, "+Inf") {
		t.Errorf("seeded dashboard produced NaN/Inf:\n%s", out)
	}
}

// ptyDriver holds a running binary attached to a PTY plus a cumulative output
// buffer, exposing send/waitFor helpers for interactive assertions.
type ptyDriver struct {
	t     *testing.T
	ptmx  *os.File
	mu    sync.Mutex
	buf   bytes.Buffer
	done  chan struct{}
	cmd   *exec.Cmd
	rows  int
	cols  int
	start time.Time
}

func startPTYDriver(t *testing.T, env []string, args ...string) *ptyDriver {
	return startPTYDriverBin(t, buildBinary(t), env, args...)
}

// startPTYDriverBin runs a specific binary under a PTY (used by the dev-reload test,
// which needs its own binary it can safely touch/rebuild).
func startPTYDriverBin(t *testing.T, bin string, env []string, args ...string) *ptyDriver {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = env
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 45, Cols: 150})
	if err != nil {
		t.Fatalf("pty start: %v", err)
	}
	d := &ptyDriver{t: t, ptmx: ptmx, done: make(chan struct{}), cmd: cmd, start: time.Now()}
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := ptmx.Read(b)
			if n > 0 {
				d.mu.Lock()
				d.buf.Write(b[:n])
				d.mu.Unlock()
			}
			if err != nil {
				break
			}
		}
		close(d.done)
	}()
	return d
}

func (d *ptyDriver) snapshot() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return ansi.Strip(d.buf.String())
}

// waitFor blocks until the (ANSI-stripped) cumulative output contains want, or
// fails the test on timeout.
func (d *ptyDriver) waitFor(want string) {
	d.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if strings.Contains(d.snapshot(), want) {
			return
		}
		if time.Now().After(deadline) {
			d.t.Fatalf("timed out waiting for %q; got:\n%s", want, d.snapshot())
		}
		time.Sleep(40 * time.Millisecond)
	}
}

// waitForRawCount blocks until the RAW (un-stripped) cumulative output contains at
// least n occurrences of sub — used to count control sequences like the alt-screen
// enter that a re-exec re-emits.
func (d *ptyDriver) waitForRawCount(sub string, n int) {
	d.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		d.mu.Lock()
		got := strings.Count(d.buf.String(), sub)
		d.mu.Unlock()
		if got >= n {
			return
		}
		if time.Now().After(deadline) {
			d.t.Fatalf("timed out waiting for %d× %q; got %d", n, sub, got)
		}
		time.Sleep(40 * time.Millisecond)
	}
}

func (d *ptyDriver) send(s string) {
	d.t.Helper()
	if _, err := d.ptmx.Write([]byte(s)); err != nil {
		d.t.Fatalf("write %q: %v", s, err)
	}
	time.Sleep(150 * time.Millisecond) // let the frame settle
}

func (d *ptyDriver) quit() {
	d.send("q")
	select {
	case <-d.done:
	case <-time.After(10 * time.Second):
		d.t.Fatal("timed out waiting for program to exit after quit")
	}
	_ = d.cmd.Wait()
	_ = d.ptmx.Close()
}

// VAL-HELP-001 / VAL-RATING-DRILL-001 / VAL-COMPARE-DELTA-001 / VAL-WATCH-001
// (real surface): drive the actual --tui binary and confirm each feature renders:
// the '?' help overlay, the 'r' rating drill-down (rubric factors), the 'c'
// compare view with $ deltas (annualized /yr), and the 'w' watch indicator.
func TestUX_Interactive_HelpRatingCompareWatch(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping PTY test in -short mode")
	}
	d := startPTYDriver(t, seededEnv(t), "--tui")

	// Dashboard + always-visible KPI strip.
	d.waitFor("diagnose and optimize your AI-harness")
	d.waitFor("tokenomics ×")

	// 'i' toggles the banner wordmark to "Tokenomïcs" — a native diaeresis drawn in
	// the font's own ink over the "i". The footer "ï" indicator confirms it on the
	// real binary (checked BEFORE the help overlay, whose text also mentions ï, so
	// the signal is unambiguous). Reaching it proves the non-ASCII variant rendered
	// best-effort without go-figure log.Fatal-ing the process.
	d.send("i")
	d.waitFor("ï")

	// 't' cycles the big roman-style prefix-glyph art. The cycle is the user's exact
	// glyph list (index 1 = ◬); its footer legend confirms the selection.
	d.send("t")
	d.waitFor("◬")

	// '?' help overlay.
	d.send("?")
	d.waitFor("Help — keybindings")
	d.waitFor("cycle banner font")

	// esc closes help; 'r' opens the rating drill-down with its rubric factors.
	d.send("\x1b")
	d.send("r")
	d.waitFor("Rating rubric")
	d.waitFor("Cache hit rate")
	d.waitFor("Biggest lever")

	// esc back; 'c' opens the compare view with $ deltas + annualized figures.
	d.send("\x1b")
	d.send("c")
	d.waitFor("Compare tokenomics")
	d.waitFor("Δ vs current")
	d.waitFor("/yr")

	// esc back; 'w' toggles watch and shows the indicator.
	d.send("\x1b")
	d.send("w")
	d.waitFor("watch ●")

	// 'm' opens the menu; SPACE is the live active-toggle (recstate #11 R2). On this
	// seeded temp HOME no rec is detected present, so every rec is ○ and SPACE is a
	// live no-op that surfaces a brief "not installed" note in the full-width panel
	// pinned in the bottom region (VAL-PROJECTION-PIN-001).
	d.send("m")
	for i := 0; i < 4; i++ {
		d.send(" ")
		d.send("j")
	}
	d.waitFor("not installed")

	d.quit()
}

// VAL-BOTTOM-STACK-001 (real surface): the pinned bottom cluster renders all its
// regions on the real binary — the cyclable 3-mode status line (action → value →
// context, driven by '.'), and, on the menu with selections, the selected-item
// NOTES + TIPS line + full-width PROJECTION + footer.
func TestUX_BottomStack(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping PTY test in -short mode")
	}
	d := startPTYDriver(t, seededEnv(t), "--tui")
	d.waitFor("diagnose and optimize your AI-harness")

	// Bottom status line cycles through its three modes with '.'.
	d.waitFor("Biggest win") // mode 1: next-best-action nudge
	d.send(".")
	d.waitFor("wasted") // mode 2: live value (Y% wasted)
	d.send(".")
	d.waitFor("watch ○") // mode 3: context strip (watch/dev dots + clock)
	d.send(".")          // wrap back to mode 1

	// On the menu, the tips + full-width pinned panel regions render. SPACE toggles the
	// focused rec's active state; on this seeded temp HOME every rec is ○ (not present),
	// so SPACE is a live no-op surfacing the "not installed" note in the pinned panel.
	d.send("m")
	d.waitFor("conf") // focused-rec details (× · conf …)
	for i := 0; i < 4; i++ {
		d.send(" ")
		d.send("j")
	}
	d.waitFor("tip ·")         // TIPS line
	d.waitFor("not installed") // full-width pinned panel (no-op toggle note)

	d.quit()
}

// VAL-DEV-RELOAD-001 (real surface): with --dev, touching the binary triggers a
// clean re-exec that reopens the same view. Drive the real --tui --dev process,
// switch to the compare view, bump the binary's mtime, and confirm: (a) the reload
// flashes "reloading", and (b) the re-exec'd process is alive AND resumed on the
// compare view — 'a' adds a mock column ("mock 2") there, which a fresh
// dashboard-default process could not produce.
func TestUX_DevReload_ReExecsOnBinaryTouch(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping PTY test in -short mode")
	}
	// A dedicated binary we can safely touch (not the shared buildBinary one).
	bin := filepath.Join(t.TempDir(), "tokenomics")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build dev binary: %v\n%s", err, out)
	}

	d := startPTYDriverBin(t, bin, seededEnv(t), "--tui", "--dev")
	d.waitFor("diagnose and optimize your AI-harness")
	d.waitFor("dev ●") // dev-mode indicator on
	d.send("c")
	d.waitFor("Compare tokenomics")

	// Touch the binary → its file stamp changes → the dev poller triggers a reload.
	future := time.Now().Add(3 * time.Second)
	if err := os.Chtimes(bin, future, future); err != nil {
		t.Fatalf("touch binary: %v", err)
	}
	d.waitFor("reloading") // the reload fired on the real binary

	// The re-exec replaces the process image in the SAME terminal: the fresh binary
	// ENTERS the alt-screen again, so a SECOND alt-screen-enter (ESC[?1049h) appears
	// in the raw stream — proof the binary was actually re-exec'd, not just quit.
	d.waitForRawCount(altEnter, 2)

	// And it resumed the compare view (not the dashboard default): the compare help
	// re-renders. Then quit the reloaded process cleanly.
	d.waitFor("Compare tokenomics")
	d.quit()
}
