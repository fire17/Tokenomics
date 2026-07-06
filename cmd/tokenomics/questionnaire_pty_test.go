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

// Unit proof of the first-run gate (VAL-QA-FLOW-001): the questionnaire runs on
// an interactive TTY when there is no profile or --reconfigure is set, and is
// skipped otherwise.
func TestShouldRunQuestionnaire(t *testing.T) {
	cases := []struct {
		exists, reconfigure, interactive, want bool
	}{
		{exists: false, reconfigure: false, interactive: true, want: true},   // first run
		{exists: true, reconfigure: false, interactive: true, want: false},   // subsequent run skips
		{exists: true, reconfigure: true, interactive: true, want: true},     // forced re-run
		{exists: false, reconfigure: false, interactive: false, want: false}, // piped: cannot prompt
		{exists: false, reconfigure: true, interactive: false, want: false},  // piped: still cannot prompt
	}
	for _, c := range cases {
		if got := shouldRunQuestionnaire(c.exists, c.reconfigure, c.interactive); got != c.want {
			t.Errorf("shouldRunQuestionnaire(exists=%v reconf=%v tty=%v) = %v, want %v",
				c.exists, c.reconfigure, c.interactive, got, c.want)
		}
	}
}

// ptySession runs the binary on a pseudo-terminal with a fixed window size and
// streams its output into a buffer.
type ptySession struct {
	ptmx *os.File
	cmd  *exec.Cmd
	mu   *sync.Mutex
	buf  *bytes.Buffer
	done chan struct{}
}

func (s *ptySession) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ansi.Strip(s.buf.String())
}

func startPTY(t *testing.T, bin string, env, args []string) *ptySession {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = env
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 40, Cols: 120})
	if err != nil {
		t.Fatalf("pty start: %v", err)
	}
	s := &ptySession{ptmx: ptmx, cmd: cmd, mu: &sync.Mutex{}, buf: &bytes.Buffer{}, done: make(chan struct{})}
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := ptmx.Read(b)
			if n > 0 {
				s.mu.Lock()
				s.buf.Write(b[:n])
				s.mu.Unlock()
			}
			if err != nil {
				break
			}
		}
		close(s.done)
	}()
	return s
}

// waitFor blocks until the terminal output contains sub, failing on timeout.
func (s *ptySession) waitFor(t *testing.T, sub string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if strings.Contains(s.text(), sub) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q; got:\n%s", sub, s.text())
}

func (s *ptySession) send(b string) { _, _ = s.ptmx.Write([]byte(b)) }

func (s *ptySession) waitExit(t *testing.T, timeout time.Duration) {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(timeout):
		t.Fatal("process did not exit in time")
	}
	_ = s.cmd.Wait()
	_ = s.ptmx.Close()
}

// hermeticEnv points HOME + XDG_CONFIG_HOME at temp dirs so the run neither
// mutates real harness data nor the real ~/.config, and shares the profile
// config dir across runs in the same test.
func hermeticEnv(home, xdg string) []string {
	env := append([]string{}, os.Environ()...)
	env = append(env, "HOME="+home, "XDG_CONFIG_HOME="+xdg, "TERM=xterm-256color")
	return env
}

// VAL-QA-FLOW-001, real surface: first run (no profile) launches the
// questionnaire and writes the profile; a second run skips it; --reconfigure
// re-runs it. Also shows the written profile file (evidence).
func TestPTY_Questionnaire_FirstRunPersistsSkipReconfigure(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping PTY test in -short mode")
	}
	bin := buildBinary(t)
	home := t.TempDir()
	xdg := t.TempDir()
	env := hermeticEnv(home, xdg)
	profilePath := filepath.Join(xdg, "tokenomics", "profile.json")

	// ---- Run 1: first run → questionnaire launches and persists. ----
	s := startPTY(t, bin, env, nil)
	s.waitFor(t, "first-run setup", 15*time.Second)
	// Drive to completion: send Enter until the save confirmation appears. The
	// PTY's line discipline can swallow the first keystroke or two before raw
	// mode engages, so we keep sending until "profile saved to" shows.
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(s.text(), "profile saved to") {
			break
		}
		s.send("\r")
		time.Sleep(180 * time.Millisecond)
	}
	if !strings.Contains(s.text(), "profile saved to") {
		t.Fatalf("questionnaire did not complete; got:\n%s", s.text())
	}
	s.waitExit(t, 10*time.Second)

	data, err := os.ReadFile(profilePath)
	if err != nil {
		t.Fatalf("profile not written to tool config dir: %v", err)
	}
	// The written profile carries the schema + the collected answers.
	for _, want := range []string{`"schema_version"`, `"baseline_model"`, `"primary_driver"`, `"harnesses"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("written profile missing %q\n%s", want, data)
		}
	}
	t.Logf("written profile (%s):\n%s", profilePath, data)

	// ---- Run 2: profile exists → questionnaire is SKIPPED (dashboard shows). ----
	s2 := startPTY(t, bin, env, nil)
	s2.waitFor(t, "diagnose and optimize your AI-harness", 15*time.Second)
	if strings.Contains(s2.text(), "first-run setup") {
		t.Errorf("second run should skip the questionnaire, but it launched:\n%s", s2.text())
	}
	s2.send("q")
	s2.waitExit(t, 10*time.Second)

	// ---- Run 3: --reconfigure → questionnaire re-runs on demand. ----
	s3 := startPTY(t, bin, env, []string{"--reconfigure"})
	s3.waitFor(t, "first-run setup", 15*time.Second)
	s3.send("\x03") // ctrl+c to cancel this one
	s3.waitExit(t, 10*time.Second)
	if !strings.Contains(s3.text(), "first-run setup") {
		t.Errorf("--reconfigure did not re-launch the questionnaire:\n%s", s3.text())
	}
}
