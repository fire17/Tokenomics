package detect

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// AUTH-001 positive path: an injected Keychain-present source → oauth, with no
// live keychain needed.
func TestClaudeAuth_KeychainPresent_OAuth(t *testing.T) {
	srcs := stubSources()
	srcs.Keychain = func(service string) (bool, error) {
		if service != ClaudeKeychainService {
			t.Errorf("probed unexpected service %q", service)
		}
		return true, nil
	}
	got := ClaudeAuth(srcs)
	if got.Mode != AuthOAuth || got.Source != "keychain" {
		t.Fatalf("want oauth/keychain, got %+v", got)
	}
}

// AUTH-001 positive path: ANTHROPIC_API_KEY in env (no keychain) → api. The
// value is never read — only its presence.
func TestClaudeAuth_APIKeyEnv_API(t *testing.T) {
	srcs := stubSources()
	srcs.Keychain = func(string) (bool, error) { return false, nil } // absent
	srcs.Getenv = func(k string) string {
		if k == "ANTHROPIC_API_KEY" {
			return "sk-secret-value-should-never-leak"
		}
		return ""
	}
	got := ClaudeAuth(srcs)
	if got.Mode != AuthAPI || got.Source != "env" {
		t.Fatalf("want api/env, got %+v", got)
	}
	// No secret value in the verdict.
	if strings.Contains(got.Mode+got.Source+got.Harness, "secret") {
		t.Fatal("secret leaked into AuthResult")
	}
}

// AUTH-001 blocked path: a Keychain probe error with no API key → unknown,
// gracefully, no secret leak.
func TestClaudeAuth_Blocked_Unknown(t *testing.T) {
	srcs := stubSources()
	srcs.Keychain = func(string) (bool, error) { return false, errors.New("keychain blocked") }
	// no ANTHROPIC_API_KEY in env
	got := ClaudeAuth(srcs)
	if got.Mode != AuthUnknown || got.Source != "unavailable" {
		t.Fatalf("blocked keychain must degrade to unknown, got %+v", got)
	}
}

func TestCodexAuth(t *testing.T) {
	// OPENAI_API_KEY env → api.
	srcs := stubSources()
	srcs.Getenv = func(k string) string {
		if k == "OPENAI_API_KEY" {
			return "sk-openai"
		}
		return ""
	}
	if got := CodexAuth(srcs); got.Mode != AuthAPI || got.Source != "env" {
		t.Errorf("codex env key → api/env, got %+v", got)
	}

	// auth.json present (no env) → oauth.
	srcs = stubSources()
	srcs.Home = "/home/u"
	authFile := filepath.Join("/home/u", ".codex", "auth.json")
	srcs.FileExists = func(p string) bool { return p == authFile }
	if got := CodexAuth(srcs); got.Mode != AuthOAuth || got.Source != "auth-file" {
		t.Errorf("codex auth.json → oauth/auth-file, got %+v", got)
	}

	// nothing → unknown.
	if got := CodexAuth(stubSources()); got.Mode != AuthUnknown {
		t.Errorf("no codex creds → unknown, got %+v", got)
	}
}

// Regression (bug #7, VAL-DETECT-AUTH-001): the OAuth source (auth.json) takes
// precedence over an env API key. With BOTH present the verdict is oauth, not api
// — matching Claude's "OAuth source present ⇒ oauth, else env key ⇒ api" order.
func TestCodexAuth_OAuthPrecedesEnvKey(t *testing.T) {
	srcs := stubSources()
	srcs.Home = "/home/u"
	authFile := filepath.Join("/home/u", ".codex", "auth.json")
	srcs.FileExists = func(p string) bool { return p == authFile }
	srcs.Getenv = func(k string) string {
		if k == "OPENAI_API_KEY" {
			return "sk-openai-should-not-win"
		}
		return ""
	}
	if got := CodexAuth(srcs); got.Mode != AuthOAuth || got.Source != "auth-file" {
		t.Fatalf("OAuth source must precede env API key (VAL-DETECT-AUTH-001), got %+v", got)
	}
}

// PLAN-001 positive path: an injected oauthAccount.plan-style value maps to the
// correct tier, no live keychain/.claude.json read.
func TestClaudePlan_StubAccount(t *testing.T) {
	srcs := stubSources()
	srcs.Account = func() (Account, bool) { return Account{Plan: "max20x"}, true }
	got := ClaudePlan(srcs)
	if got.Tier != "Max 20x" || got.Confidence != "high" || got.Fallback != "" {
		t.Fatalf("plan-style value should map to Max 20x (high, no fallback), got %+v", got)
	}
	if !IsSubsidizedMax(got.Tier) {
		t.Error("Max 20x should be a subsidized Max tier for plan-arbitrage")
	}
}

// PLAN-001 fallback: no account → unknown → ask.
func TestClaudePlan_Unknown_AsksFallback(t *testing.T) {
	srcs := stubSources() // Account returns ok=false
	got := ClaudePlan(srcs)
	if got.Tier != PlanUnknown || got.Fallback != "ask" {
		t.Fatalf("undetectable Claude plan must be unknown→ask, got %+v", got)
	}
}

func TestResolveClaudePlan(t *testing.T) {
	cases := []struct {
		acct     Account
		wantTier string
		wantConf string
	}{
		{Account{Plan: "max20x"}, "Max 20x", "high"},
		{Account{OrganizationRateLimitTier: "default_claude_max_20x"}, "Max 20x", "high"},
		{Account{OrganizationRateLimitTier: "default_claude_max_5x"}, "Max 5x", "high"},
		{Account{Plan: "pro"}, "Pro", "high"},
		{Account{Plan: "free"}, "Free", "high"},
		{Account{}, PlanUnknown, "unknown"},
		{Account{Plan: "some_new_tier"}, "some_new_tier", "low"},
	}
	for _, c := range cases {
		tier, conf := resolveClaudePlan(c.acct)
		if tier != c.wantTier || conf != c.wantConf {
			t.Errorf("resolveClaudePlan(%+v) = (%q,%q), want (%q,%q)", c.acct, tier, conf, c.wantTier, c.wantConf)
		}
	}
}

// PLAN-001: Codex plan from injected rollout (rate_limits.plan_type), no creds.
func TestCodexPlan_StubRollout(t *testing.T) {
	srcs := stubSources()
	srcs.CodexRollout = func() (CodexRollout, bool) { return CodexRollout{PlanType: "free", TotalTokens: 242236}, true }
	got := CodexPlan(srcs)
	if got.Tier != "free" || got.Confidence != "high" || got.Fallback != "" {
		t.Fatalf("codex plan_type should map to free/high, got %+v", got)
	}

	// no rollout → unknown → ask.
	if got := CodexPlan(stubSources()); got.Tier != PlanUnknown || got.Fallback != "ask" {
		t.Fatalf("no codex rollout → unknown→ask, got %+v", got)
	}
}

func TestDetectCompaction(t *testing.T) {
	// env disables it.
	srcs := stubSources()
	srcs.Getenv = func(k string) string {
		if k == "DISABLE_AUTOCOMPACT" {
			return "1"
		}
		return ""
	}
	if got := DetectCompaction(srcs); got != TriDisabled {
		t.Errorf("DISABLE_AUTOCOMPACT=1 → TriDisabled, got %v", got)
	}

	// settings.json enables it.
	srcs = stubSources()
	srcs.Home = "/home/u"
	settings := filepath.Join("/home/u", ".claude", "settings.json")
	srcs.ReadFile = func(p string) ([]byte, error) {
		if p == settings {
			return []byte(`{"autoCompactEnabled":true}`), nil
		}
		return nil, errNoFile
	}
	if got := DetectCompaction(srcs); got != TriEnabled {
		t.Errorf("autoCompactEnabled:true → TriEnabled, got %v", got)
	}

	// nothing detectable → unknown (NA), never a false green.
	if got := DetectCompaction(stubSources()); got != TriUnknown {
		t.Errorf("no setting → TriUnknown, got %v", got)
	}
}

func TestDetectCompaction_AutocompactSkill(t *testing.T) {
	// The user's installed `autocompact` skill means auto-compaction is in force
	// (its nexus watcher compacts at a cap) — a definite enable with no native
	// setting present at all.
	srcs := stubSources()
	srcs.Home = "/home/u"
	want := filepath.Join("/home/u", ".claude", "skills", "autocompact", "SKILL.md")
	srcs.FileExists = func(p string) bool { return p == want }
	if got := DetectCompaction(srcs); got != TriEnabled {
		t.Errorf("autocompact skill installed → TriEnabled, got %v", got)
	}
	// It overrides an explicit native disable — the skill compacts regardless.
	srcs.Getenv = func(string) string { return "1" }
	if got := DetectCompaction(srcs); got != TriEnabled {
		t.Errorf("autocompact skill should override native disable, got %v", got)
	}
}

// lastTokenCount takes the LAST token_count event (cumulative), not a sum.
func TestLastTokenCount_LastNotSum(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "rollout-x.jsonl")
	// Two token_count events; the LAST cumulative total is 300, not 100+300.
	content := strings.Join([]string{
		`{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"plan_type":"pro"},"info":{"total_token_usage":{"total_tokens":100}}}}`,
		`{"type":"turn_context","payload":{"type":"turn_context","model":"gpt-5.5"}}`,
		`{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"plan_type":"free"},"info":{"total_token_usage":{"total_tokens":300}}}}`,
	}, "\n")
	if err := os.WriteFile(f, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	roll, ok := lastTokenCount(os.ReadFile, f)
	if !ok {
		t.Fatal("expected a token_count")
	}
	if roll.TotalTokens != 300 {
		t.Errorf("TotalTokens = %d, want 300 (last, not summed)", roll.TotalTokens)
	}
	if roll.PlanType != "free" {
		t.Errorf("PlanType = %q, want last event's 'free'", roll.PlanType)
	}
}

// defaultCodexRollout finds the newest rollout, skips backups, reads plan_type.
func TestDefaultCodexRollout_SkipsBackupsPicksNewest(t *testing.T) {
	home := t.TempDir()
	mk := func(rel, plan string, tokens int) {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		line := `{"payload":{"type":"token_count","rate_limits":{"plan_type":"` + plan + `"},"info":{"total_token_usage":{"total_tokens":` + itoa(tokens) + `}}}}`
		if err := os.WriteFile(p, []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Older real session, a nested backup dir (must be skipped even though its
	// name sorts newest), and the newest real session.
	mk(".codex/sessions/2026/05/06/rollout-2026-05-06T10-00-00-aaaa.jsonl", "pro", 111)
	mk(".codex/sessions/backup_9999/rollout-2026-12-31T23-59-59-zzzz.jsonl", "enterprise", 999)
	mk(".codex/sessions/2026/05/06/rollout-2026-05-06T12-00-00-bbbb.jsonl", "free", 242236)

	srcs := stubSources()
	srcs.Home = home
	srcs.ReadFile = os.ReadFile
	roll, ok := defaultCodexRollout(srcs)
	if !ok {
		t.Fatal("expected rollout data")
	}
	if roll.PlanType != "free" {
		t.Errorf("PlanType = %q, want newest real session 'free' (backup skipped)", roll.PlanType)
	}
	if roll.TotalTokens != 242236 {
		t.Errorf("TotalTokens = %d, want 242236", roll.TotalTokens)
	}
}

// Regression (real-machine shape): the newest session carries usage but no
// plan_type, while an older session has plan_type. Usage must come from the
// newest session and plan_type must fall back to the older one.
func TestDefaultCodexRollout_PlanFallbackAcrossFiles(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".codex", "sessions", "2026", "05", "10")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Newest by name: usage present, rate_limits absent (no plan_type).
	newest := `{"payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":2546016}}}}`
	if err := os.WriteFile(filepath.Join(dir, "rollout-2026-05-10T14-31-41-newest.jsonl"), []byte(newest), 0o644); err != nil {
		t.Fatal(err)
	}
	// Older: has plan_type 'free'.
	older := `{"payload":{"type":"token_count","rate_limits":{"plan_type":"free"},"info":{"total_token_usage":{"total_tokens":633391}}}}`
	if err := os.WriteFile(filepath.Join(dir, "rollout-2026-05-06T15-02-21-older.jsonl"), []byte(older), 0o644); err != nil {
		t.Fatal(err)
	}
	srcs := stubSources()
	srcs.Home = home
	srcs.ReadFile = os.ReadFile
	roll, ok := defaultCodexRollout(srcs)
	if !ok {
		t.Fatal("expected rollout data")
	}
	if roll.TotalTokens != 2546016 {
		t.Errorf("TotalTokens = %d, want newest session's 2546016", roll.TotalTokens)
	}
	if roll.PlanType != "free" {
		t.Errorf("PlanType = %q, want fallback 'free' from older session", roll.PlanType)
	}
}

// defaultAccount parses oauthAccount plan fields from a real-shaped .claude.json.
func TestDefaultAccount_ParsesClaudeJSON(t *testing.T) {
	home := t.TempDir()
	claudeJSON := filepath.Join(home, ".claude.json")
	body := `{"oauthAccount":{"organizationRateLimitTier":"default_claude_max_20x","billingType":"stripe_subscription","emailAddress":"someone@example.com"}}`
	if err := os.WriteFile(claudeJSON, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	srcs := stubSources()
	srcs.Home = home
	srcs.ReadFile = os.ReadFile
	acct, ok := defaultAccount(srcs)
	if !ok {
		t.Fatal("expected account to be readable")
	}
	if acct.OrganizationRateLimitTier != "default_claude_max_20x" {
		t.Errorf("tier = %q", acct.OrganizationRateLimitTier)
	}
	tier, conf := resolveClaudePlan(acct)
	if tier != "Max 20x" || conf != "high" {
		t.Errorf("resolved (%q,%q), want (Max 20x, high)", tier, conf)
	}
}

// itoa avoids strconv import churn in the test above.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
