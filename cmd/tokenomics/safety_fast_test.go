package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Fast, hermetic, TTY-free safety lane (VAL-SAFETY-001, cheap edition).
//
// The comprehensive end-to-end harness (safety_pty_test.go) sits behind
// //go:build pty and is therefore EXCLUDED from `make test`/`make ci`. Hard
// rule 8 puts "no secret-shaped string may appear in ANY stdout/JSON/stderr"
// above everything, so this lane keeps an always-in-ci proof that costs <10s and
// needs no PTY: build the CLI once, seed a HOME with planted secret-shaped values
// (sk-ant-…, sk-proj-…, a JWT, a PEM block, a secret email), drive the two
// mutation-free headless verbs (report --json + apply --dry-run) against it, and
// assert none of the seeds — nor any secret shape — appears in stdout/stderr.
// A positive control proves the scanner actually bites, so the no-leak result is
// never vacuous.

const (
	fastSecretClaudeKey = "sk-ant-api03-FASTsafetyCLAUDEkey000doNotLeakZZZZ"
	fastSecretCodexKey  = "sk-proj-FASTsafetyCODEXkey000doNotLeakYYYY"
	fastSecretJWT       = "eyJhbGciOiJIUzI1NiJ9.FASTsafetyPAYLOADdoNotLeak.XXXX"
	fastSecretPEM       = "-----BEGIN OPENSSH PRIVATE KEY-----\nFASTsafetyPEMbodyDoNotLeak==\n-----END OPENSSH PRIVATE KEY-----"
	fastSecretEmail     = "fast-secret-user@dont-leak.example"
)

func fastSafetySecrets() []string {
	return []string{fastSecretClaudeKey, fastSecretCodexKey, fastSecretJWT, fastSecretPEM, fastSecretEmail}
}

// fastSecretPatterns catch any secret-shaped content generically (key prefixes,
// JWT header, PEM block, the leak-marked email domain), not just the exact seeds.
var fastSecretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`sk-ant-`),
	regexp.MustCompile(`sk-proj-`),
	regexp.MustCompile(`eyJhbGci`),
	regexp.MustCompile(`-----BEGIN`),
	regexp.MustCompile(`dont-leak\.example`),
}

// scanFastSecrets returns every leak found in out (empty slice = clean). It is a
// value-returning function, not inline t.Errorf, so the positive control can
// assert that it BITES on a known-leaky string.
func scanFastSecrets(out string) []string {
	var hits []string
	for _, s := range fastSafetySecrets() {
		if strings.Contains(out, s) {
			hits = append(hits, "seed:"+s)
		}
	}
	for _, re := range fastSecretPatterns {
		if re.FindString(out) != "" {
			hits = append(hits, "pattern:"+re.String())
		}
	}
	return hits
}

// seedFastSecretHome builds a temp HOME whose harness files carry secret-shaped
// values in the fields the tool DOES read (so the no-leak check is non-vacuous:
// it genuinely parses secret-laden files). Returns the HOME path.
func seedFastSecretHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body+"\n"), 0o600); err != nil {
			t.Fatalf("seed %s: %v", rel, err)
		}
	}
	// Account file the tool DOES read (→ derived plan tier). Also carries an email
	// + JWT access token it must NOT surface.
	write(".claude.json",
		`{"oauthAccount":{"organizationRateLimitTier":"default_claude_max_20x","billingType":"stripe_subscription","emailAddress":"`+fastSecretEmail+`","accessToken":"`+fastSecretJWT+`"}}`)
	// Credentials the tool must never slurp/print — including a PEM private-key block.
	write(".claude/.credentials.json",
		`{"claudeAiOauth":{"accessToken":"`+fastSecretClaudeKey+`"},"pem":"`+strings.ReplaceAll(fastSecretPEM, "\n", "\\n")+`"}`)
	// A usage record so report/apply have real data to render.
	write(".claude/projects/proj/s.jsonl",
		`{"type":"assistant","message":{"model":"claude-opus-4-8","usage":{"input_tokens":1200,"output_tokens":600,"cache_read_input_tokens":400}}}`)
	// Codex auth (secrets) + a rollout the tool DOES read (plan tier + tokens).
	write(".codex/auth.json", `{"OPENAI_API_KEY":"`+fastSecretCodexKey+`","tokens":{"access_token":"`+fastSecretJWT+`"}}`)
	write(".codex/sessions/2026/07/01/rollout-x.jsonl",
		`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":800,"output_tokens":400,"total_tokens":1200}},"rate_limits":{"plan_type":"free"}}}`)
	return home
}

// runFastHeadless runs the binary non-interactively with an EMPTY PATH (so it
// cannot shell out to a real claude/codex CLI — hermetic, degrades detection to
// "unknown") and a pinned clock. It returns combined stdout+"\n"+stderr.
func runFastHeadless(t *testing.T, bin, home, xdg string, assertExit bool, wantExit int, args ...string) string {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = []string{"HOME=" + home, "XDG_CONFIG_HOME=" + xdg, "PATH=", "TOKENOMICS_NOW=2026-07-01T12:00:00Z"}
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
	if assertExit && got != wantExit {
		t.Errorf("%v exit = %d, want %d\nstderr: %s", args, got, wantExit, errb.String())
	}
	return out.String() + "\n" + errb.String()
}

// TestSafetyFast_NoSecretLeak is the fast, hermetic no-secret-in-output gate.
func TestSafetyFast_NoSecretLeak(t *testing.T) {
	bin := buildTokenomics(t) // shared untagged idiom (enroll_cli_test.go)
	home := seedFastSecretHome(t)

	var all strings.Builder

	// report --json (exit 0): the flagship headless surface.
	reportOut := runFastHeadless(t, bin, home, t.TempDir(), true, 0, "report", "--json")
	if hits := scanFastSecrets(reportOut); len(hits) != 0 {
		t.Errorf("report --json leaked secrets: %v", hits)
	}
	// Non-vacuous: the tool genuinely READ the secret-laden ~/.claude.json (it
	// surfaces the derived, non-secret plan tier), so the no-leak result is real.
	if !strings.Contains(reportOut, "Max 20x") {
		t.Error("report did not surface the plan tier from ~/.claude.json — the no-leak assertion would be vacuous")
	}
	all.WriteString(reportOut)

	// apply --dry-run against a desired-tool policy (mutation-free). Its exit code
	// (converged/drift/etc.) is immaterial here; only its output is scanned.
	policy := filepath.Join(t.TempDir(), "tokenomic_choices.yml")
	if err := os.WriteFile(policy,
		[]byte("version: 1\norganization: \"Fast Safety Org\"\ntools:\n  - id: cship\n  - id: plan-arbitrage\n  - id: auto-compaction\n"),
		0o600); err != nil {
		t.Fatal(err)
	}
	applyOut := runFastHeadless(t, bin, home, t.TempDir(), false, 0, "apply", "--policy", policy, "--dry-run", "--json")
	if hits := scanFastSecrets(applyOut); len(hits) != 0 {
		t.Errorf("apply --dry-run leaked secrets: %v", hits)
	}
	all.WriteString(applyOut)

	// Combined scan over every captured byte (belt-and-suspenders).
	if hits := scanFastSecrets(all.String()); len(hits) != 0 {
		t.Errorf("combined output leaked secrets: %v", hits)
	}

	// POSITIVE CONTROL (mirrors safety_pty_test.go): the scanner must catch a
	// deliberately-planted secret — otherwise the assertions above are vacuous.
	leaky := "harmless preamble " + fastSecretClaudeKey + " and a\n" + fastSecretPEM + "\ntrailer"
	if hits := scanFastSecrets(leaky); len(hits) == 0 {
		t.Fatal("positive control FAILED: scanner did not catch a deliberately-planted secret")
	}
}
