package main

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"tokenomics/internal/core/policy"
)

// captureRunPipe drives the real CLI entrypoint with stdout wired to an OS PIPE
// (never a TTY) and returns the exit code plus the piped stdout bytes. A pipe is
// the faithful "output is redirected to a pipe" surface VAL-HEADLESS-004 names —
// os.Pipe()'s read end is drained concurrently so a large report never deadlocks
// on the ~64 KB pipe buffer. stderr stays a temp file.
func captureRunPipe(t *testing.T, args ...string) (code int, stdout string) {
	t.Helper()
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errF, err := os.CreateTemp(t.TempDir(), "err")
	if err != nil {
		t.Fatal(err)
	}
	defer errF.Close()

	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(pr)
		done <- string(b)
	}()

	code = run(args, pw, errF)
	pw.Close()
	stdout = <-done
	pr.Close()
	return code, stdout
}

// writePolicy is defined in apply_test.go (same package): it drops a policy file
// under a fresh temp dir and returns its path. Reused here for the fixtures.

const fixturePolicyBody = "version: 1\norganization: TestOrg\ntools:\n" +
	"  - id: ponytail\n" +
	"  - id: caveman\n    desired: false\n"

// VAL-HEADLESS-004: every headless subcommand runs with no TTY and produces
// well-formed piped output — no ANSI escape sequences, no interactive prompt —
// with dispatch preceding any TTY logic (a pipe is not a TTY, yet the command
// still runs and exits cleanly). Proven under a real OS pipe.
func TestHeadless_NoTTY_CleanPipedOutput(t *testing.T) {
	hermeticHome(t)
	pol := writePolicy(t, fixturePolicyBody)

	cases := []struct {
		name string
		args []string
	}{
		{"report", []string{"report", "--json"}},
		{"policy", []string{"policy", "--policy", pol}},
		{"policy-lint", []string{"policy", "lint", "--policy", pol}},
		{"apply-dry-run", []string{"apply", "--policy", pol, "--dry-run", "--json"}},
		{"apply", []string{"apply", "--policy", pol, "--json"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out := captureRunPipe(t, tc.args...)
			// apply on a machine with drift may legitimately return non-zero
			// (4 drift / 6 sensitivity); the contract is about clean output, not a
			// specific code. Only a usage/internal error (1/2) would signal a broken
			// non-TTY dispatch.
			if code == 1 || code == 2 {
				t.Fatalf("%v: exit %d signals a dispatch/usage failure; output:\n%s", tc.args, code, out)
			}
			// No ANSI escape sequences (CSI / ESC) in piped output.
			if strings.ContainsRune(out, 0x1b) {
				t.Errorf("%v: piped output contains an ANSI escape (0x1b):\n%q", tc.args, out)
			}
			// No interactive-prompt tells.
			for _, prompt := range []string{"(y/n)", "[Y/n]", "Press ", "? ("} {
				if strings.Contains(out, prompt) {
					t.Errorf("%v: piped output looks interactive (%q):\n%s", tc.args, prompt, out)
				}
			}
		})
	}
}

// VAL-HEADLESS-005: apply and policy --json are deterministic and byte-stable —
// running each twice on the same fixture (under a pinned clock) yields identical
// bytes. The determinism comes from SetEscapeHTML(false) + sorted keys + no map
// fields in CentralReport.JSON(); the pinned TOKENOMICS_NOW makes generated_at
// stable so the CLI surface is reproducible end-to-end.
func TestHeadless_JSON_ByteStable(t *testing.T) {
	hermeticHome(t)
	t.Setenv("TOKENOMICS_NOW", "2026-07-02T12:00:00Z")
	pol := writePolicy(t, fixturePolicyBody)

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"policy", []string{"policy", "--policy", pol}},
		{"apply", []string{"apply", "--policy", pol, "--json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c1, out1 := captureRunPipe(t, tc.args...)
			c2, out2 := captureRunPipe(t, tc.args...)
			if c1 != c2 {
				t.Fatalf("%v: exit codes differ across runs: %d vs %d", tc.args, c1, c2)
			}
			if out1 != out2 {
				t.Errorf("%v: --json output not byte-stable across runs:\n--- run1 ---\n%s\n--- run2 ---\n%s", tc.args, out1, out2)
			}
			// The output must be valid, HTML-unescaped JSON.
			var m map[string]any
			if err := json.Unmarshal([]byte(out1), &m); err != nil {
				t.Fatalf("%v: output is not valid JSON: %v", tc.args, err)
			}
		})
	}
}

// VAL-HEADLESS-006: the emitted CentralReport is secret-free — an apply run in an
// environment seeded with secret env vars and a fake harness path never echoes
// any of those values into the report bytes. The report carries only ids, bools,
// host facts, headline economics, and the compliance/sensitivity classification.
func TestHeadless_Report_SecretFree(t *testing.T) {
	hermeticHome(t)
	t.Setenv("TOKENOMICS_NOW", "2026-07-02T12:00:00Z")

	secrets := map[string]string{
		"ANTHROPIC_API_KEY":     "sk-ant-SECRETVALUE-9f8e7d6c5b4a",
		"OPENAI_API_KEY":        "sk-proj-TOPSECRET-abcdef123456",
		"AWS_SECRET_ACCESS_KEY": "wJalrXUtnFEMI-SECRET-KEY-EXAMPLE",
		"MY_HARNESS_TOKEN":      "hunter2-do-not-leak",
	}
	for k, v := range secrets {
		t.Setenv(k, v)
	}
	pol := writePolicy(t, fixturePolicyBody)

	code, out := captureRunPipe(t, "apply", "--policy", pol, "--json")
	if code == 1 || code == 2 {
		t.Fatalf("apply failed to run: exit %d\n%s", code, out)
	}
	// The report must be well-formed cr2 JSON.
	var rep policy.CentralReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("apply --json not a CentralReport: %v\n%s", err, out)
	}
	// None of the secret VALUES appear anywhere in the report bytes.
	for name, val := range secrets {
		if strings.Contains(out, val) {
			t.Errorf("report leaked secret %s value %q:\n%s", name, val, out)
		}
	}
}

// VAL-HEADLESS-008: apply and policy emit the SAME top-level type
// policy.CentralReport (cr2). The spine ingests one schema and never branches on
// the producing command: both --json outputs unmarshal into the same Go type,
// with `reconcile` ABSENT for policy and POPULATED for apply.
func TestHeadless_ApplyAndPolicy_OneSchema(t *testing.T) {
	hermeticHome(t)
	t.Setenv("TOKENOMICS_NOW", "2026-07-02T12:00:00Z")
	pol := writePolicy(t, fixturePolicyBody)

	// policy path.
	pc, policyOut := captureRunPipe(t, "policy", "--policy", pol)
	if pc != 0 {
		t.Fatalf("policy exit %d:\n%s", pc, policyOut)
	}
	// apply path (drift is fine; we only need the report to be emitted).
	ac, applyOut := captureRunPipe(t, "apply", "--policy", pol, "--json")
	if ac == 1 || ac == 2 {
		t.Fatalf("apply exit %d:\n%s", ac, applyOut)
	}

	var policyRep, applyRep policy.CentralReport
	if err := json.Unmarshal([]byte(policyOut), &policyRep); err != nil {
		t.Fatalf("policy output is not a CentralReport: %v", err)
	}
	if err := json.Unmarshal([]byte(applyOut), &applyRep); err != nil {
		t.Fatalf("apply output is not a CentralReport: %v", err)
	}
	// Same schema version.
	if policyRep.SchemaVersion != policy.CentralReportSchemaVersion || applyRep.SchemaVersion != policy.CentralReportSchemaVersion {
		t.Errorf("schema mismatch: policy=%q apply=%q want=%q", policyRep.SchemaVersion, applyRep.SchemaVersion, policy.CentralReportSchemaVersion)
	}
	// reconcile: absent for policy, populated for apply (structural parity, one schema).
	if policyRep.Reconcile != nil {
		t.Errorf("policy path must leave reconcile nil; got %+v", policyRep.Reconcile)
	}
	if applyRep.Reconcile == nil {
		t.Error("apply path must populate reconcile")
	}
	// The `reconcile` KEY is omitted (omitempty) on the policy raw bytes.
	var policyRaw map[string]any
	if err := json.Unmarshal([]byte(policyOut), &policyRaw); err != nil {
		t.Fatal(err)
	}
	if _, ok := policyRaw["reconcile"]; ok {
		t.Errorf("policy raw JSON must omit the reconcile key; got %v", policyRaw["reconcile"])
	}
}

// VAL-HEADLESS-009: policy/apply runs never auto-upload — the Upload block stays
// {enabled:false, status:"reporting-only"} on both paths (honest status since
// revamp B1: the mTLS transport EXISTS behind `tokenomics agent push`, it is just
// never invoked here), and an apply run performs NO outbound network I/O. Network-
// freedom is proven structurally: apply resolves policy from a local file,
// assembles the snapshot, and executes the default NoopExecutor — no transport is
// wired into this path, so the Upload block is inert.
func TestHeadless_Upload_DeferredSeam(t *testing.T) {
	hermeticHome(t)
	t.Setenv("TOKENOMICS_NOW", "2026-07-02T12:00:00Z")
	pol := writePolicy(t, fixturePolicyBody)

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"policy", []string{"policy", "--policy", pol}},
		{"apply", []string{"apply", "--policy", pol, "--json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out := captureRunPipe(t, tc.args...)
			if code == 1 || code == 2 {
				t.Fatalf("%v exit %d:\n%s", tc.args, code, out)
			}
			var rep policy.CentralReport
			if err := json.Unmarshal([]byte(out), &rep); err != nil {
				t.Fatalf("%v: not a CentralReport: %v", tc.args, err)
			}
			if rep.Upload.Enabled {
				t.Errorf("%v: Upload.Enabled must be false (no auto-upload); got true", tc.args)
			}
			if rep.Upload.Status != "reporting-only" {
				t.Errorf("%v: Upload.Status = %q, want \"reporting-only\"", tc.args, rep.Upload.Status)
			}
		})
	}
}
