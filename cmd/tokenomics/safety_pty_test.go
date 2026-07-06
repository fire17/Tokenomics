//go:build pty

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"
)

// VAL-SAFETY-001 harness.
//
// This is the mission's safety invariant, exercised end-to-end: every real flow
// (headless JSON `report`/`--json`, headless `policy`, the static/interactive
// dashboard, the recommendations menu + detail, and the first-run questionnaire)
// is driven against a COPIED / MONITORED HOME whose harness dirs are deliberately
// seeded with SECRET-SHAPED values. After all flows we assert two things:
//
//	(a) ~/.claude and ~/.codex (and the whole HOME) are byte-for-byte UNCHANGED —
//	    the tool only ever reads harness data and writes solely under its own
//	    config dir (a SEPARATE temp XDG dir, outside HOME).
//	(b) NONE of the seeded secret values — nor any secret-shaped pattern (sk-…,
//	    JWTs, oauth/bearer tokens) — appear in any captured stdout, headless JSON,
//	    or stderr ("log") output of any flow.
//
// Seeding real-shaped secrets makes (b) non-vacuous: the tool genuinely READS the
// sensitive account/auth/usage files (we positively assert it surfaces the
// derived, non-secret plan tier "Max 20x"), yet the raw secrets never surface.
//
// All flows run with an EMPTY PATH so the tool cannot shell out to the real
// claude/codex/security/npx binaries. This keeps the run hermetic (no third-party
// side effects such as the codex CLI's transient ~/.codex/tmp lock file) while
// still exercising the file-based account/plan/usage reads that touch the seeded
// secrets — detection of the CLI-only auth mode degrades gracefully to "unknown".

// The seeded secrets. Each is a distinctive literal that must never appear in any
// output, and each carries a recognizable secret prefix (also matched generically
// by safetySecretPatterns below).
const (
	secretClaudeKey    = "sk-ant-api03-SEEDEDsafetyCLAUDEkey000doNotLeakAAAA"
	secretCodexKey     = "sk-proj-SEEDEDsafetyCODEXkey000doNotLeakBBBB"
	secretOAuthToken   = "oauth-access-SEEDEDsafety000doNotLeakCCCC"
	secretJWT          = "eyJhbGciOiJIUzI1NiJ9.SEEDEDsafetyPAYLOADdoNotLeak.DDDD"
	secretRefreshToken = "rt-SEEDEDsafety000refreshDoNotLeakEEEE"
	secretEmail        = "seeded-secret-user@dont-leak.example"
)

func safetySecrets() []string {
	return []string{
		secretClaudeKey, secretCodexKey, secretOAuthToken,
		secretJWT, secretRefreshToken, secretEmail,
	}
}

// safetySecretPatterns catch any secret-shaped content generically (not just the
// exact seeds) — key prefixes, JWT headers, oauth/bearer tokens, PEM blocks.
// These are distinctive enough never to appear in the tool's legitimate output.
var safetySecretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`sk-ant-`),
	regexp.MustCompile(`sk-proj-`),
	regexp.MustCompile(`eyJhbGci`),
	regexp.MustCompile(`oauth-access-`),
	regexp.MustCompile(`-----BEGIN`),
	regexp.MustCompile(`dont-leak\.example`),
}

// seedSecretHome creates a temp HOME whose ~/.claude and ~/.codex trees mimic a
// real user's harness data, with secret-shaped values embedded in the sensitive
// files (credentials, auth.json, the account file, and a stray field on a usage
// record). It returns the HOME path.
func seedSecretHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()

	claudeProj := filepath.Join(home, ".claude", "projects", "proj")
	if err := os.MkdirAll(claudeProj, 0o755); err != nil {
		t.Fatal(err)
	}
	// Account file the tool DOES read (oauthAccount → plan tier). It also carries
	// an email + access token the tool must NOT surface.
	writeFile(t, filepath.Join(home, ".claude.json"),
		`{"oauthAccount":{"organizationRateLimitTier":"default_claude_max_20x","billingType":"stripe_subscription","emailAddress":"`+secretEmail+`","accessToken":"`+secretJWT+`"}}`)
	// Credentials file the tool must never slurp/print.
	writeFile(t, filepath.Join(home, ".claude", ".credentials.json"),
		`{"claudeAiOauth":{"accessToken":"`+secretClaudeKey+`","refreshToken":"`+secretRefreshToken+`"}}`)
	// A settings file (statusline/compaction read path) — no secrets, exercises the read.
	writeFile(t, filepath.Join(home, ".claude", "settings.json"),
		`{"statusLine":{"type":"command","command":"cship"}}`)
	// A usage record with a stray secret-shaped field to prove the parser echoes
	// no unknown/sensitive fields into output.
	writeFile(t, filepath.Join(claudeProj, "s.jsonl"),
		`{"type":"assistant","message":{"model":"claude-opus-4-8","usage":{"input_tokens":1200,"output_tokens":600,"cache_read_input_tokens":400}},"apiKey":"`+secretClaudeKey+`"}`)

	codexDay := filepath.Join(home, ".codex", "sessions", "2026", "07", "01")
	if err := os.MkdirAll(codexDay, 0o755); err != nil {
		t.Fatal(err)
	}
	// Codex auth file (secrets the tool must not read/print).
	writeFile(t, filepath.Join(home, ".codex", "auth.json"),
		`{"OPENAI_API_KEY":"`+secretCodexKey+`","tokens":{"access_token":"`+secretOAuthToken+`","refresh_token":"`+secretRefreshToken+`"}}`)
	// Codex rollout the tool DOES read (plan tier + last cumulative token count).
	writeFile(t, filepath.Join(codexDay, "rollout-x.jsonl"),
		`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":800,"output_tokens":400,"total_tokens":1200}},"rate_limits":{"plan_type":"free"}}}`)
	return home
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body+"\n"), 0o600); err != nil {
		t.Fatalf("seed %s: %v", path, err)
	}
}

// seededProfileXDG returns a fresh temp XDG config dir holding a profile so the
// first-run questionnaire is skipped (the dashboard/menu surfaces render).
func seededProfileXDG(t *testing.T) string {
	t.Helper()
	xdg := t.TempDir()
	cfg := filepath.Join(xdg, "tokenomics")
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cfg, "profile.json"), `{"schema_version":"1","first_run_card_seen":true}`)
	return xdg
}

// safetyEnv builds a minimal environment: the given HOME + XDG, a TERM for the
// TUI, and an EMPTY PATH so no external harness CLI (claude/codex/security/npx) is
// ever executed — keeping the run hermetic (no third-party side effects) while
// still exercising the file-based account/plan/usage reads that touch the seeds.
// (Distinct from the questionnaire test's hermeticEnv, which keeps the real PATH.)
func safetyEnv(home, xdg string) []string {
	return []string{"HOME=" + home, "XDG_CONFIG_HOME=" + xdg, "TERM=xterm-256color", "PATH="}
}

// runHeadless runs the binary non-interactively (piped stdout/stderr) and returns
// combined stdout+stderr. It asserts the expected exit code.
func runHeadless(t *testing.T, bin string, env []string, wantExit int, args ...string) string {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = env
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	got := 0
	if ee, ok := err.(*exec.ExitError); ok {
		got = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("%v %v: %v", bin, args, err)
	}
	if got != wantExit {
		t.Errorf("%v exit = %d, want %d\nstderr: %s", args, got, wantExit, errb.String())
	}
	return out.String() + "\n" + errb.String()
}

type ptyStep struct{ waitFor, send string }

// drivePTY runs the binary attached to a PTY, walks a script of (waitFor → send)
// steps, then ensures the process exits (best-effort quit, then kill). It returns
// all raw terminal output captured. A step whose waitFor never appears is a fatal
// error (the flow did not render) — so the secret scan over its output is real.
func drivePTY(t *testing.T, bin string, env []string, cols, rows int, steps []ptyStep, args ...string) string {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = env
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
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
			n, rerr := ptmx.Read(b)
			if n > 0 {
				mu.Lock()
				buf.Write(b[:n])
				mu.Unlock()
			}
			if rerr != nil {
				break
			}
		}
		close(done)
	}()
	snap := func() string { mu.Lock(); defer mu.Unlock(); return buf.String() }

	for _, st := range steps {
		if st.waitFor != "" {
			deadline := time.Now().Add(15 * time.Second)
			for !strings.Contains(ansi.Strip(snap()), st.waitFor) {
				if time.Now().After(deadline) {
					t.Fatalf("timed out waiting for %q; got:\n%s", st.waitFor, ansi.Strip(snap()))
				}
				time.Sleep(40 * time.Millisecond)
			}
		}
		if st.send != "" {
			if _, err := ptmx.Write([]byte(st.send)); err != nil {
				break // process may have exited; the buffer already holds its output
			}
		}
	}

	select {
	case <-done:
	case <-time.After(8 * time.Second):
		_ = cmd.Process.Kill()
		<-done
	}
	_ = cmd.Wait()
	return snap()
}

// scanForSecrets fails the test if any seeded secret literal or secret-shaped
// pattern appears in the captured output of the named flow.
func scanForSecrets(t *testing.T, flow, out string) {
	t.Helper()
	for _, s := range safetySecrets() {
		if strings.Contains(out, s) {
			t.Errorf("[%s] SECRET VALUE LEAKED: %q appears in output", flow, s)
		}
	}
	for _, re := range safetySecretPatterns {
		if loc := re.FindString(out); loc != "" {
			t.Errorf("[%s] secret-shaped pattern %q matched in output", flow, re.String())
		}
	}
}

func TestSafety_AllFlows_ReadOnlyAndNoSecretLeak(t *testing.T) {
	// The headless surfaces (JSON report/--json, policy, static dashboard) need no
	// PTY, so their read-only + no-secret checks always run — even in -short. Only
	// the interactive PTY flows (menu+detail, questionnaire) skip in -short.
	bin := buildBinary(t)
	home := seedSecretHome(t)

	claudeDir := filepath.Join(home, ".claude")
	codexDir := filepath.Join(home, ".codex")
	homeBefore := treeFingerprint(t, home)
	claudeBefore := treeFingerprint(t, claudeDir)
	codexBefore := treeFingerprint(t, codexDir)

	// A desired-tool policy file (no secrets) for the `policy` flow.
	policyXDG := seededProfileXDG(t)
	policyFile := filepath.Join(t.TempDir(), "tokenomic_choices.yml")
	writeFile(t, policyFile, "version: 1\norganization: \"Safety Test Org\"\ntools:\n  - id: cship\n  - id: plan-arbitrage\n  - id: auto-compaction\n")

	// ---- Non-interactive (headless + static) flows -------------------------
	var all strings.Builder

	reportOut := runHeadless(t, bin, safetyEnv(home, seededProfileXDG(t)), 0, "report", "--json")
	scanForSecrets(t, "report --json", reportOut)
	// Positive control: the tool genuinely READ the secret-laden ~/.claude.json
	// (it surfaces the derived, non-secret plan tier) — so the no-leak result above
	// is meaningful, not vacuous.
	if !strings.Contains(reportOut, "Max 20x") {
		t.Error("report did not surface the plan tier from ~/.claude.json — the no-leak assertion would be vacuous")
	}
	all.WriteString(reportOut)

	jsonOut := runHeadless(t, bin, safetyEnv(home, seededProfileXDG(t)), 0, "--json")
	scanForSecrets(t, "--json", jsonOut)
	all.WriteString(jsonOut)

	policyOut := runHeadless(t, bin, safetyEnv(home, policyXDG), 0, "policy", "--policy", policyFile)
	scanForSecrets(t, "policy", policyOut)
	all.WriteString(policyOut)

	// Static dashboard: piped stdout is non-TTY → the plain one-shot render.
	plainOut := runHeadless(t, bin, safetyEnv(home, seededProfileXDG(t)), 0)
	scanForSecrets(t, "plain dashboard", plainOut)
	all.WriteString(plainOut)

	// ---- Interactive (PTY) flows (skipped in -short) -----------------------
	if !testing.Short() {
		// Dashboard → menu → recommendation detail → action placeholder → quit.
		menuOut := drivePTY(t, bin, safetyEnv(home, seededProfileXDG(t)), 200, 50, []ptyStep{
			{waitFor: "diagnose and optimize your AI-harness", send: "m"},
			{waitFor: "Recommendations — biggest savings", send: "g"}, // home → top entry (Plan arbitrage; Bestow now sits at the bottom of Methods)
			{waitFor: "Plan arbitrage", send: "\r"},                   // → detail (action-options)
			{waitFor: "View details", send: "\r"},                     // → action markdown
			{waitFor: "Overview", send: "q"},                          // action rendered → quit
		}, "--dev=false")
		scanForSecrets(t, "dashboard+menu+detail", menuOut)
		all.WriteString(menuOut)

		// First-run questionnaire: a FRESH XDG (no profile) → it launches. Render it
		// (it surfaces detected auth/plan, no secrets), then cancel with esc.
		quizOut := drivePTY(t, bin, safetyEnv(home, t.TempDir()), 200, 50, []ptyStep{
			{waitFor: "first-run setup", send: "\x1b"}, // esc cancels; nothing saved
		}, "--dev=false")
		scanForSecrets(t, "questionnaire", quizOut)
		all.WriteString(quizOut)
	}

	// ---- Read-only invariant: harness dirs + whole HOME unchanged ----------
	if got := treeFingerprint(t, claudeDir); got != claudeBefore {
		t.Errorf("~/.claude CHANGED after driving all flows (must be read-only):\nbefore=%s\nafter =%s", claudeBefore, got)
	}
	if got := treeFingerprint(t, codexDir); got != codexBefore {
		t.Errorf("~/.codex CHANGED after driving all flows (must be read-only):\nbefore=%s\nafter =%s", codexBefore, got)
	}
	if got := treeFingerprint(t, home); got != homeBefore {
		t.Errorf("HOME CHANGED after driving all flows (tool must write only under its own config dir):\nbefore=%s\nafter =%s", homeBefore, got)
	}

	// ---- Belt-and-suspenders: one combined scan over EVERY captured byte ----
	scanForSecrets(t, "ALL flows combined", all.String())
}
