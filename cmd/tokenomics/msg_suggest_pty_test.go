//go:build pty

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/usercatalog"
)

// VAL-SUGGEST-005 (real surface): the REAL binary's `msg suggest --rec ID`
// emits a kind:suggestion from a seeded local authored rec — JSON on stdout,
// exit 0, no TUI (piped stdio), and no secret values even with a
// secret-seeded HOME (the safety harness's scan).
func TestPTY_MsgSuggestJSON(t *testing.T) {
	bin := buildBinary(t)

	// A HOME carrying secret-shaped harness data (the tool must print none of
	// it) and an isolated XDG config dir seeded through the REAL packages.
	home := seedSecretHome(t)
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	rec := registry.Recommendation{
		ID:                  "prompt-cache-warmer",
		Title:               "Prompt Cache Warmer",
		EffectiveMultiplier: 1.8,
		Description:         "Keeps the prompt cache warm across sessions to cut cold-start input costs.",
	}
	var uc usercatalog.Store
	if err := uc.Add(rec); err != nil {
		t.Fatal(err)
	}
	if _, err := usercatalog.Save(uc); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(xdg, "tokenomics", "profile.json"),
		[]byte(`{"schema_version":"1","first_run_card_seen":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := ptyEnv(home, xdg)

	out := runHeadless(t, bin, env, 0, "msg", "suggest", "--rec", rec.ID)
	scanForSecrets(t, "msg suggest --rec", out)

	start := strings.Index(out, "{")
	if start < 0 {
		t.Fatalf("no JSON in output:\n%s", out)
	}
	var payload struct {
		Suggested msg.Message `json:"suggested"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out[start:])), &payload); err != nil {
		t.Fatalf("parse msg suggest JSON: %v\n%s", err, out)
	}
	if payload.Suggested.Kind != "suggestion" {
		t.Errorf("kind = %q, want suggestion", payload.Suggested.Kind)
	}
	if want := msg.SuggestionThread(rec.Title); payload.Suggested.ThreadID != want {
		t.Errorf("thread_id = %q, want %q", payload.Suggested.ThreadID, want)
	}
	if !payload.Suggested.Unsent() {
		t.Errorf("seq = %d, want the unsent 0 sentinel", payload.Suggested.Seq)
	}

	// The unknown-rec error path on the real surface: exit 1, still no TUI.
	errOut := runHeadless(t, bin, env, 1, "msg", "suggest", "--rec", "no-such-rec")
	scanForSecrets(t, "msg suggest error path", errOut)
	if !strings.Contains(errOut, "no-such-rec") {
		t.Errorf("error output should name the missing rec:\n%s", errOut)
	}
}
