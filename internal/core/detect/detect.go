// Package detect implements harness/tool/auth/plan detection for the Tokenomics
// core engine (mission-001 M3). It answers four questions about the current
// machine, all read-only and secret-safe (AGENTS.md hard rules #1 and #6):
//
//   - which AI harnesses are installed, at what path and version (HARNESS-001);
//   - which recommendation-catalog tools are present, via each tool's documented
//     signature, plus the method-item presence RULES (TOOL-001);
//   - the auth mode (OAuth vs API) per harness, degrading to "unknown" when a
//     credential source is blocked, never printing a secret VALUE (AUTH-001);
//   - the plan/account tier per harness, with a manual-fallback signal when the
//     Claude plan is undetectable (PLAN-001).
//
// Every external input the detectors touch — PATH lookup, command execution,
// file existence/contents, environment, the macOS Keychain probe, the Claude
// account source, and the Codex rollout source — is routed through the Sources
// seam so positive paths, green-state toggling, and the blocked/empty paths can
// be proven deterministically with injected stubs (AGENTS.md "Testable seams
// required"), not only against live machine state.
//
// This is a core engine package (VAL-ARCH-001): it imports only the standard
// library and the core safeio package, never a presentation/TUI package.
package detect

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"tokenomics/internal/core/safeio"
)

// probeTimeout bounds every external command a default source runs (version
// queries, the Keychain existence probe) so detection never hangs the binary
// when a harness or the credential store is slow or blocked.
const probeTimeout = 5 * time.Second

// Sources are the injectable seams every detector reads through. The zero value
// is not usable; construct real sources with DefaultSources or hand-build a
// stub in tests. Each field is a function/value so a test can substitute an
// empty PATH, a fake MCP entry, a present/absent/blocked Keychain, a stubbed
// account, or stubbed Codex rollout data without touching the real machine.
type Sources struct {
	// Home is the resolved home directory used to build harness data paths
	// (~/.claude, ~/.codex, ~/.cargo). Empty in stubs that avoid the filesystem.
	Home string

	// LookPath resolves a binary name to an absolute path, reporting whether it
	// is on PATH. Stubbing it to always-miss proves the absent path.
	LookPath func(name string) (path string, found bool)
	// Run executes name with args and returns its combined stdout+stderr. It is
	// used only for --version style probes; callers must not pass secrets.
	Run func(ctx context.Context, name string, args ...string) (string, error)

	// FileExists reports whether a path exists (skill dirs, cargo bins, auth
	// files). ReadFile reads a file read-only (settings, .claude.json, .mcp.json).
	FileExists func(path string) bool
	ReadFile   func(path string) ([]byte, error)
	// Getenv reads an environment variable. Auth detection checks only whether
	// a credential env var is SET; it never reads or emits the value.
	Getenv func(key string) string

	// Keychain reports whether a credential item named service exists in the
	// OS credential store. It returns only a boolean presence and an error; it
	// never returns or logs the secret value. An error means "blocked/unknown"
	// and the caller degrades to "unknown" (AUTH-001 Scope).
	Keychain func(service string) (present bool, err error)

	// Account returns the Claude account/plan facts (from ~/.claude.json
	// oauthAccount by default). ok is false when the source is unavailable, in
	// which case plan detection reports "unknown → ask".
	Account func() (account Account, ok bool)
	// CodexRollout returns Codex plan/usage facts read from rollout JSONL (no
	// credentials). ok is false when no usable rollout data is found.
	CodexRollout func() (rollout CodexRollout, ok bool)
}

// Account carries the plan-relevant fields of Claude's ~/.claude.json
// oauthAccount object. No credential/token values live here. The resolver in
// plan.go reads these in preference order; a stub may set just one field.
type Account struct {
	// Plan is a hypothetical explicit oauthAccount.plan value (the "plan-style"
	// field named by PLAN-001); checked first when present.
	Plan string
	// OrganizationRateLimitTier / UserRateLimitTier are the tier fields Claude
	// actually populates today (e.g. "default_claude_max_20x").
	OrganizationRateLimitTier string
	UserRateLimitTier         string
	// BillingType is informational (e.g. "stripe_subscription"); not a secret.
	BillingType string
}

// CodexRollout carries the plan tier and cumulative usage read from the most
// recent Codex rollout session (rate_limits.plan_type + last token_count).
type CodexRollout struct {
	PlanType    string
	TotalTokens int64
}

// DefaultSources returns Sources backed by the real machine: PATH lookup and
// command execution via os/exec, filesystem via os/safeio, the macOS Keychain
// via `security`, the Claude account from ~/.claude.json, and Codex plan/usage
// from ~/.codex rollout JSONL. All reads are read-only and secret-safe.
func DefaultSources() Sources {
	home, _ := os.UserHomeDir()
	s := Sources{
		Home: home,
		LookPath: func(name string) (string, bool) {
			p, err := exec.LookPath(name)
			return p, err == nil
		},
		Run: func(ctx context.Context, name string, args ...string) (string, error) {
			ctx, cancel := context.WithTimeout(ctx, probeTimeout)
			defer cancel()
			out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
			return string(out), err
		},
		FileExists: func(path string) bool {
			_, err := os.Stat(path)
			return err == nil
		},
		ReadFile: safeio.ReadFile,
		Getenv:   os.Getenv,
		Keychain: defaultKeychain,
	}
	// Account and CodexRollout close over s so they reuse the same read-only
	// filesystem seam (and honor Home).
	s.Account = func() (Account, bool) { return defaultAccount(s) }
	s.CodexRollout = func() (CodexRollout, bool) { return defaultCodexRollout(s) }
	return s
}

// defaultKeychain probes the macOS Keychain for an item named service using
// `security find-generic-password -s <service>` WITHOUT -w/-g, so the secret is
// never retrieved or printed — only the item's existence (exit code) is used.
// On non-macOS hosts, or on any error/timeout, it reports (false, err) so the
// caller degrades to "unknown" rather than guessing.
func defaultKeychain(service string) (bool, error) {
	if runtime.GOOS != "darwin" {
		return false, errKeychainUnsupported
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	// -s selects by service; no -w/-g means metadata only, never the password.
	cmd := exec.CommandContext(ctx, "security", "find-generic-password", "-s", service)
	// Discard all output: it may contain account attributes we neither need nor
	// want to surface. Only the exit status matters.
	cmd.Stdout = nil
	cmd.Stderr = nil
	err := cmd.Run()
	if err != nil {
		// A non-zero exit is the normal "item absent" signal; distinguish it
		// from a real failure so a genuine block still degrades to unknown.
		if _, ok := err.(*exec.ExitError); ok {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// errKeychainUnsupported marks a host without the macOS Keychain; the caller
// falls through to the API-key env check and then to "unknown".
var errKeychainUnsupported = keychainErr("keychain probe unsupported on this platform")

type keychainErr string

func (e keychainErr) Error() string { return string(e) }

// Request configures a full detection pass. Zero values are filled with
// sensible defaults (DefaultHarnessSpecs, empty tool list).
type Request struct {
	// HarnessSpecs are the harnesses to detect; nil → DefaultHarnessSpecs.
	HarnessSpecs []HarnessSpec
	// ToolIDs are the distribution-signature catalog entries to detect (the
	// non-method recommendations). Method entries are handled by the rules.
	ToolIDs []string
}

// Result is the full detection outcome the engine folds into the snapshot: the
// installed harnesses, per-harness auth and plan, the method-item rule results,
// and the catalog-tool presences.
type Result struct {
	Harnesses []HarnessResult `json:"harnesses"`
	Auth      []AuthResult    `json:"auth"`
	Plans     []PlanResult    `json:"plans"`
	Methods   []MethodResult  `json:"methods"`
	Tools     []ToolResult    `json:"tools"`
}

// HarnessByID returns the detection result for a harness ID (a zero,
// absent result if the harness was not detected).
func (r Result) HarnessByID(id string) HarnessResult {
	for _, h := range r.Harnesses {
		if h.ID == id {
			return h
		}
	}
	return HarnessResult{ID: id}
}

// AuthFor returns the auth verdict for a harness ID (empty result if absent).
func (r Result) AuthFor(harness string) AuthResult {
	for _, a := range r.Auth {
		if a.Harness == harness {
			return a
		}
	}
	return AuthResult{Harness: harness, Mode: AuthUnknown}
}

// PlanFor returns the plan verdict for a harness ID (unknown result if absent).
func (r Result) PlanFor(harness string) PlanResult {
	for _, p := range r.Plans {
		if p.Harness == harness {
			return p
		}
	}
	return PlanResult{Harness: harness, Tier: PlanUnknown, Confidence: "unknown", Fallback: "ask"}
}

// Detect runs a full detection pass through the injectable sources. It reads
// the Codex rollout at most once and derives both the Codex plan and the
// codex-utilization usage signal from it, so a live run does not scan the
// session tree twice.
func Detect(ctx context.Context, srcs Sources, req Request) Result {
	specs := req.HarnessSpecs
	if specs == nil {
		specs = DefaultHarnessSpecs()
	}

	res := Result{
		Harnesses: Harnesses(ctx, srcs, specs),
		Auth:      Auth(srcs),
	}

	claudePlan := ClaudePlan(srcs)

	// One Codex rollout read feeds both the plan and the usage signal.
	var (
		roll   CodexRollout
		rollOK bool
	)
	if srcs.CodexRollout != nil {
		roll, rollOK = srcs.CodexRollout()
	}
	codexPlan := PlanResult{Harness: "codex", Tier: PlanUnknown, Confidence: "unknown", Fallback: "ask"}
	if rollOK && strings.TrimSpace(roll.PlanType) != "" {
		codexPlan = PlanResult{Harness: "codex", Tier: roll.PlanType, Confidence: "high"}
	}
	res.Plans = []PlanResult{claudePlan, codexPlan}

	res.Methods = Methods(MethodInputs{
		ClaudePlanTier:   claudePlan.Tier,
		HaveClaudePlan:   claudePlan.Tier != PlanUnknown,
		CodexUsageTokens: roll.TotalTokens,
		HaveCodexData:    rollOK,
		Compaction:       DetectCompaction(srcs),
	})

	for _, id := range req.ToolIDs {
		res.Tools = append(res.Tools, DetectTool(srcs, id, SignaturesForID(id)))
	}
	return res
}

// firstNonEmpty returns the first non-empty, trimmed string, or "".
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
