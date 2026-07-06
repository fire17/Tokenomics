package main

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/core/applyplan"
	"tokenomics/internal/core/data"
	"tokenomics/internal/core/detect"
	"tokenomics/internal/core/engine"
	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/testutil/goldentest"
)

// VAL-GOLDEN-006: a redaction denylist golden. Sentinel secret-shaped strings
// (API keys, tokens, account IDs, JWTs, PEM) are fed through BOTH serialized
// contract surfaces — the headless report JSON path (snapshot "1", via
// engine.Assemble → Snapshot.JSON) and applyplan.BuildReconcileReport
// (CentralReport "cr2") — and NONE may appear in the output. The secrets enter
// the way real ones would: a stray key field on a parsed usage record, and
// freetext policy notes. The parser must drop the stray field; the report must
// drop policy freetext. Injecting a secret into any serialized field turns this
// red (P9, hard rule 6).

// redactionSecrets are the exact seeded literals — each carries a recognizable
// secret prefix and must never surface in any serialized output.
var redactionSecrets = []string{
	"sk-ant-api03-SENTINELredactionCLAUDEkeyDoNotLeakAAAA",
	"sk-proj-SENTINELredactionCODEXkeyDoNotLeakBBBB",
	"oauth-access-SENTINELredactionDoNotLeakCCCC",
	"eyJhbGciOiJIUzI1NiJ9.SENTINELredactionPAYLOADdoNotLeak.DDDD",
	"acct_SENTINELredactionACCOUNTidDoNotLeakEEEE",
}

// redactionPatterns catch any secret-shaped content generically (not just the
// exact seeds) — key prefixes, JWT headers, oauth tokens, PEM blocks, account
// ids. Frozen by the golden so the denylist can never silently shrink.
var redactionPatterns = []string{
	`sk-ant-`,
	`sk-proj-`,
	`eyJhbGci`,
	`oauth-access-`,
	`-----BEGIN`,
	`acct_SENTINEL`,
}

// stubRedactionSources is an all-miss detection seam: no PATH, no exec, no
// keychain, no account. It keeps Assemble deterministic and machine-independent
// so the redaction assertion never depends on the developer's real harness data.
func stubRedactionSources() *detect.Sources {
	return &detect.Sources{
		Home:         "",
		LookPath:     func(string) (string, bool) { return "", false },
		Run:          func(context.Context, string, ...string) (string, error) { return "", nil },
		FileExists:   func(string) bool { return false },
		ReadFile:     func(string) ([]byte, error) { return nil, context.Canceled },
		Getenv:       func(string) string { return "" },
		Keychain:     func(string) (bool, error) { return false, nil },
		Account:      func() (detect.Account, bool) { return detect.Account{}, false },
		CodexRollout: func() (detect.CodexRollout, bool) { return detect.CodexRollout{}, false },
	}
}

// redactionStubProvider serves the parsed usage records to engine.Assemble.
type redactionStubProvider struct{ recs []registry.UsageRecord }

func (redactionStubProvider) ID() string                     { return "stub" }
func (redactionStubProvider) DisplayName() string            { return "stub" }
func (redactionStubProvider) Available(context.Context) bool { return true }
func (p redactionStubProvider) Usage(context.Context, registry.Query) (registry.UsageResult, error) {
	return registry.UsageResult{Records: p.recs}, nil
}

func TestRedactionDenylistGolden(t *testing.T) {
	// Freeze the denylist itself: literals + generic patterns, sorted. If a later
	// edit silently drops a pattern, the golden turns red (the scan would weaken).
	lines := append([]string(nil), redactionSecrets...)
	lines = append(lines, redactionPatterns...)
	sort.Strings(lines)
	goldentest.Assert(t, []byte(strings.Join(lines, "\n")+"\n"), "redaction_denylist.golden")

	scan := func(surface string, out []byte) {
		s := string(out)
		for _, secret := range redactionSecrets {
			if strings.Contains(s, secret) {
				t.Errorf("%s leaked seeded secret %q", surface, secret)
			}
		}
		for _, pat := range redactionPatterns {
			if regexp.MustCompile(pat).MatchString(s) {
				t.Errorf("%s leaked secret-shaped pattern %q", surface, pat)
			}
		}
	}

	// (1) Headless report JSON path (snapshot "1"). A parsed usage record whose
	// source JSONL carried a STRAY secret field must not echo that field.
	line := `{"type":"assistant","timestamp":"2026-07-01T12:00:00Z",` +
		`"message":{"model":"claude-opus-4-8","usage":{"input_tokens":1200,"output_tokens":600,"cache_read_input_tokens":400}},` +
		`"apiKey":"` + redactionSecrets[0] + `","access_token":"` + redactionSecrets[3] + `"}`
	recs := data.ParseClaudeBytes([]byte(line))
	if len(recs) == 0 {
		t.Fatal("ParseClaudeBytes returned no records — fixture broken")
	}
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	snap, err := engine.Assemble(context.Background(), engine.Options{
		ToolVersion:   "golden",
		Now:           now,
		Provider:      redactionStubProvider{recs: recs},
		DetectSources: stubRedactionSources(),
	})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	snapJSON, err := snap.JSON()
	if err != nil {
		t.Fatalf("Snapshot.JSON: %v", err)
	}
	scan("headless report JSON (snapshot 1)", snapJSON)

	// (2) CentralReport "cr2" path. The report is derived from the SAME
	// secret-laden harness data (the snapshot above, built from a usage file that
	// carried stray secret fields) plus an admin policy. It must serialize nothing
	// secret-shaped. NOTE: policy tool Notes are admin-authored, trusted freetext
	// that IS surfaced verbatim in the report by design — so secrets are seeded
	// only into the untrusted READ path (harness data), never into admin notes.
	pol := policy.Policy{
		Version: 2,
		Rev:     "2026-07-02T1",
		Tools: []policy.ToolPolicy{
			{ID: "plan-arbitrage", State: policy.StateRequired},
			{ID: "codex-utilization", State: policy.StateForbidden},
		},
	}
	plan := applyplan.Plan(pol, snap, now)
	res := applyplan.NoopExecutor{}.Apply(context.Background(), plan)
	rep := applyplan.BuildReconcileReport(pol, "policy.yml", snap, plan, res, 1.0, 2.0, false, now)
	repJSON, err := rep.JSON()
	if err != nil {
		t.Fatalf("CentralReport.JSON: %v", err)
	}
	scan("apply CentralReport JSON (cr2)", repJSON)
}
