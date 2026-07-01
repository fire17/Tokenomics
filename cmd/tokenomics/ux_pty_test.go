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
	if err := os.WriteFile(filepath.Join(cfgDir, "profile.json"), []byte(`{"schema_version":"1"}`), 0o600); err != nil {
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
	t.Helper()
	cmd := exec.Command(buildBinary(t), args...)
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

	// 'i' toggles the banner wordmark to "Tokenomïcs": the big lettering gains a
	// diaeresis "· ·" over the i (a pattern the KPI/footer " · " separators never
	// produce). Reaching this proves the real binary rendered the non-ASCII variant
	// best-effort without go-figure log.Fatal-ing the process.
	d.send("i")
	d.waitFor("· ·")

	// 't' cycles a decorative prefix glyph to the left of the banner (raw unicode,
	// never fed to go-figure). One press selects "◬"; reaching it proves the real
	// binary rendered the glyph accent without crashing.
	d.send("t")
	d.waitFor("◬")

	d.quit()
}
