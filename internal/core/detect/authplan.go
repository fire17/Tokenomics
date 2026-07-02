package detect

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ---------------------------------------------------------------------------
// Auth-mode detection (OAuth vs API), secret-safe (AUTH-001).
// ---------------------------------------------------------------------------

// Auth modes.
const (
	AuthOAuth   = "oauth"
	AuthAPI     = "api"
	AuthUnknown = "unknown"
)

// AuthResult is one harness's auth-mode verdict. Source names how it was
// decided (keychain / env / auth-file / unavailable). No secret VALUE is ever
// stored or emitted — only the mode and its provenance.
type AuthResult struct {
	Harness string `json:"harness"`
	Mode    string `json:"mode"`
	Source  string `json:"source,omitempty"`
}

// ClaudeKeychainService is the macOS Keychain item Claude Code stores its
// OAuth credentials under; its mere presence implies OAuth.
const ClaudeKeychainService = "Claude Code-credentials"

// ClaudeAuth determines Claude's auth mode: Keychain item present ⇒ oauth; else
// ANTHROPIC_API_KEY set ⇒ api; else unknown. A blocked/unavailable Keychain
// probe degrades to unknown (never a crash, never a secret).
func ClaudeAuth(srcs Sources) AuthResult {
	res := AuthResult{Harness: "claude", Mode: AuthUnknown}
	if srcs.Keychain != nil {
		if present, err := srcs.Keychain(ClaudeKeychainService); err == nil && present {
			res.Mode = AuthOAuth
			res.Source = "keychain"
			return res
		}
		// err != nil → blocked/unavailable: fall through to the env check, then
		// remain unknown. present==false with no err also falls through.
	}
	if srcs.Getenv != nil && strings.TrimSpace(srcs.Getenv("ANTHROPIC_API_KEY")) != "" {
		res.Mode = AuthAPI
		res.Source = "env"
		return res
	}
	res.Source = "unavailable"
	return res
}

// CodexAuth determines Codex's auth mode analogously to ClaudeAuth, honoring the
// same OAuth-source-first precedence (VAL-DETECT-AUTH-001): the ~/.codex/auth.json
// credential file present ⇒ oauth (ChatGPT login, best-effort — the file is 0600
// and never read for its contents); else OPENAI_API_KEY/CODEX_API_KEY set ⇒ api;
// else unknown.
func CodexAuth(srcs Sources) AuthResult {
	res := AuthResult{Harness: "codex", Mode: AuthUnknown}
	if srcs.FileExists != nil && srcs.Home != "" {
		if srcs.FileExists(filepath.Join(srcs.Home, ".codex", "auth.json")) {
			res.Mode = AuthOAuth
			res.Source = "auth-file"
			return res
		}
	}
	if srcs.Getenv != nil {
		if strings.TrimSpace(srcs.Getenv("OPENAI_API_KEY")) != "" || strings.TrimSpace(srcs.Getenv("CODEX_API_KEY")) != "" {
			res.Mode = AuthAPI
			res.Source = "env"
			return res
		}
	}
	res.Source = "unavailable"
	return res
}

// Auth returns the per-harness auth verdicts (Claude then Codex).
func Auth(srcs Sources) []AuthResult {
	return []AuthResult{ClaudeAuth(srcs), CodexAuth(srcs)}
}

// ---------------------------------------------------------------------------
// Plan/account-type detection with fallback (PLAN-001).
// ---------------------------------------------------------------------------

// PlanResult is one harness's plan verdict. Tier is the resolved plan (e.g.
// "Max 20x", "free") or "unknown". When Fallback is "ask", the questionnaire
// should offer a manual selection.
type PlanResult struct {
	Harness    string `json:"harness"`
	Tier       string `json:"tier"`
	Confidence string `json:"confidence"`
	Fallback   string `json:"fallback,omitempty"`
}

// PlanUnknown is the tier used when no plan could be detected.
const PlanUnknown = "unknown"

// ClaudePlan resolves the Claude plan from the injectable account source (no
// credentials read). When the account is unavailable or the tier is
// unrecognized it is marked unknown with Fallback "ask".
func ClaudePlan(srcs Sources) PlanResult {
	res := PlanResult{Harness: "claude", Tier: PlanUnknown, Confidence: "unknown", Fallback: "ask"}
	if srcs.Account == nil {
		return res
	}
	acct, ok := srcs.Account()
	if !ok {
		return res
	}
	tier, conf := resolveClaudePlan(acct)
	if tier == PlanUnknown {
		return res // keep Fallback "ask"
	}
	res.Tier = tier
	res.Confidence = conf
	res.Fallback = ""
	return res
}

// resolveClaudePlan maps the account's plan-relevant fields to a normalized
// tier + confidence. It reads oauthAccount.plan first (the "plan-style" value
// named by PLAN-001), then the rate-limit tier fields Claude populates today.
// A recognized value is "high" confidence; an unrecognized non-empty value is
// echoed at "low" confidence; nothing recognizable yields "unknown".
func resolveClaudePlan(a Account) (tier, confidence string) {
	raw := strings.ToLower(firstNonEmpty(a.Plan, a.OrganizationRateLimitTier, a.UserRateLimitTier))
	if raw == "" {
		return PlanUnknown, "unknown"
	}
	switch {
	case strings.Contains(raw, "max_20x"), strings.Contains(raw, "max20x"), strings.Contains(raw, "max-20x"):
		return "Max 20x", "high"
	case strings.Contains(raw, "max_5x"), strings.Contains(raw, "max5x"), strings.Contains(raw, "max-5x"):
		return "Max 5x", "high"
	case strings.Contains(raw, "max"):
		return "Max", "high"
	case strings.Contains(raw, "team"):
		return "Team", "high"
	case strings.Contains(raw, "enterprise"):
		return "Enterprise", "high"
	case strings.Contains(raw, "pro"):
		return "Pro", "high"
	case strings.Contains(raw, "free"):
		return "Free", "high"
	default:
		// Non-empty but unrecognized: surface it, low confidence, no fallback
		// prompt suppression (caller keeps Fallback via the PlanUnknown guard,
		// so return a distinct tier at low confidence).
		return raw, "low"
	}
}

// CodexPlan resolves the Codex plan from rollout data (rate_limits.plan_type),
// no credentials. Unknown when no rollout data is available.
func CodexPlan(srcs Sources) PlanResult {
	res := PlanResult{Harness: "codex", Tier: PlanUnknown, Confidence: "unknown", Fallback: "ask"}
	if srcs.CodexRollout == nil {
		return res
	}
	roll, ok := srcs.CodexRollout()
	if !ok || strings.TrimSpace(roll.PlanType) == "" {
		return res
	}
	res.Tier = roll.PlanType
	res.Confidence = "high"
	res.Fallback = ""
	return res
}

// Plans returns the per-harness plan verdicts (Claude then Codex).
func Plans(srcs Sources) []PlanResult {
	return []PlanResult{ClaudePlan(srcs), CodexPlan(srcs)}
}

// ---------------------------------------------------------------------------
// Auto-compaction setting detection (feeds the auto-compaction method rule).
// ---------------------------------------------------------------------------

// DetectCompaction reports whether Claude's auto-compaction setting is
// detectably enabled/disabled, else TriUnknown. It checks, in order: the
// DISABLE_AUTOCOMPACT / CLAUDE_CODE_DISABLE_AUTO_COMPACT env vars (truthy ⇒
// disabled), then an "autoCompactEnabled" boolean in ~/.claude/settings.json.
// When neither is present it returns TriUnknown so the method rule reports NA,
// never a false green.
func DetectCompaction(srcs Sources) Tristate {
	// The user's own auto-compaction skill (the AutoCompact project's `autocompact`
	// nexus watcher) actively compacts at a context cap — so an installed
	// `autocompact` skill means auto-compaction is IN FORCE even if native Claude
	// Code auto-compaction is off. Treat its presence as a definite enable, checked
	// before the native env/settings signals it can legitimately override.
	if skillDirPresent(srcs, "autocompact") {
		return TriEnabled
	}
	if srcs.Getenv != nil {
		for _, k := range []string{"DISABLE_AUTOCOMPACT", "CLAUDE_CODE_DISABLE_AUTO_COMPACT"} {
			if isTruthy(srcs.Getenv(k)) {
				return TriDisabled
			}
		}
	}
	if srcs.ReadFile != nil && srcs.Home != "" {
		if data, err := srcs.ReadFile(filepath.Join(srcs.Home, ".claude", "settings.json")); err == nil {
			var doc struct {
				AutoCompactEnabled *bool `json:"autoCompactEnabled"`
			}
			if json.Unmarshal(data, &doc) == nil && doc.AutoCompactEnabled != nil {
				if *doc.AutoCompactEnabled {
					return TriEnabled
				}
				return TriDisabled
			}
		}
	}
	return TriUnknown
}

func isTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// Default source implementations for the account and Codex rollout seams.
// ---------------------------------------------------------------------------

// defaultAccount reads the plan-relevant oauthAccount fields from
// ~/.claude.json. It never reads or returns credential/token values.
func defaultAccount(srcs Sources) (Account, bool) {
	if srcs.ReadFile == nil || srcs.Home == "" {
		return Account{}, false
	}
	data, err := srcs.ReadFile(filepath.Join(srcs.Home, ".claude.json"))
	if err != nil {
		return Account{}, false
	}
	var doc struct {
		OAuthAccount struct {
			Plan                      string `json:"plan"`
			OrganizationRateLimitTier string `json:"organizationRateLimitTier"`
			UserRateLimitTier         string `json:"userRateLimitTier"`
			BillingType               string `json:"billingType"`
		} `json:"oauthAccount"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return Account{}, false
	}
	a := Account{
		Plan:                      doc.OAuthAccount.Plan,
		OrganizationRateLimitTier: doc.OAuthAccount.OrganizationRateLimitTier,
		UserRateLimitTier:         doc.OAuthAccount.UserRateLimitTier,
		BillingType:               doc.OAuthAccount.BillingType,
	}
	if firstNonEmpty(a.Plan, a.OrganizationRateLimitTier, a.UserRateLimitTier) == "" {
		return a, false // account object exists but carries no plan signal
	}
	return a, true
}

// maxRolloutScan bounds how many recent rollout files defaultCodexRollout reads
// before giving up, so plan detection stays fast on machines with many sessions.
const maxRolloutScan = 30

// defaultCodexRollout finds the most recent valid Codex rollout session and
// returns its plan_type + cumulative total_tokens from the LAST token_count
// event (cumulative — not summed). Backup/copy session trees are skipped. No
// credentials are read.
func defaultCodexRollout(srcs Sources) (CodexRollout, bool) {
	if srcs.Home == "" {
		return CodexRollout{}, false
	}
	root := filepath.Join(srcs.Home, ".codex", "sessions")
	var files []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable subtree → skip, never fail detection
		}
		// Only the portion BELOW the sessions root decides backup exclusion, so
		// an unrelated ancestor dir name (e.g. a temp path) never trips it.
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			rel = path
		}
		if d.IsDir() {
			if path != root && isBackupPath(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, "rollout-") && strings.HasSuffix(name, ".jsonl") && !isBackupPath(rel) {
			files = append(files, path)
		}
		return nil
	})
	if len(files) == 0 {
		return CodexRollout{}, false
	}
	// Timestamped names sort chronologically; scan newest first.
	sort.Sort(sort.Reverse(sort.StringSlice(files)))
	if len(files) > maxRolloutScan {
		files = files[:maxRolloutScan]
	}
	readFile := srcs.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	// Usage comes from the newest session that has any token_count; plan_type is
	// the newest NON-EMPTY plan across sessions, because rate_limits (and thus
	// plan_type) is present on only some token_count events — the most recent
	// session may carry usage but no plan_type.
	var (
		out   CodexRollout
		found bool
	)
	for _, f := range files {
		fc, ok := lastTokenCount(readFile, f)
		if !ok {
			continue
		}
		if !found {
			out.TotalTokens = fc.TotalTokens // newest session's recent usage
			found = true
		}
		if out.PlanType == "" && fc.PlanType != "" {
			out.PlanType = fc.PlanType
		}
		if found && out.PlanType != "" {
			break // have both usage and a plan tier
		}
	}
	return out, found
}

// isBackupPath reports whether a session path is a stale backup/copy tree that
// must be excluded (per MEMORY.md: "sessions copy update", "sessions_backup_*",
// "sessions_update", "~/.codex_backup_*").
func isBackupPath(path string) bool {
	lower := strings.ToLower(path)
	return strings.Contains(lower, "backup") ||
		strings.Contains(lower, "copy") ||
		strings.Contains(lower, "sessions_update") ||
		strings.Contains(lower, "sessions update")
}

// lastTokenCount reads a rollout file and returns the plan_type + cumulative
// total_tokens from the LAST token_count event (rate_limits carried on that
// event). ok is false when the file has no token_count event.
func lastTokenCount(readFile func(string) ([]byte, error), path string) (CodexRollout, bool) {
	data, err := readFile(path)
	if err != nil {
		return CodexRollout{}, false
	}
	var (
		out   CodexRollout
		found bool
	)
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024) // rollout lines can be large
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var rec struct {
			Payload struct {
				Type       string `json:"type"`
				RateLimits struct {
					PlanType string `json:"plan_type"`
				} `json:"rate_limits"`
				Info struct {
					TotalTokenUsage struct {
						TotalTokens int64 `json:"total_tokens"`
					} `json:"total_token_usage"`
				} `json:"info"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &rec) != nil {
			continue
		}
		if rec.Payload.Type != "token_count" {
			continue
		}
		// Cumulative: keep overwriting so the LAST event's total wins (never
		// summed). plan_type appears on only some events, so keep the last
		// NON-EMPTY one rather than blanking it from a later event.
		out.TotalTokens = rec.Payload.Info.TotalTokenUsage.TotalTokens
		if pt := rec.Payload.RateLimits.PlanType; pt != "" {
			out.PlanType = pt
		}
		found = true
	}
	return out, found
}
