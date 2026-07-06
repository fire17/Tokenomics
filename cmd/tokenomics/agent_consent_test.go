package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"tokenomics/internal/store"
)

// TestAgentConsentCLI_GrantRevokeFrame drives the real `tokenomics agent consent`
// verb: grant → show → revoke → show, asserting the local consents.json reflects
// each change (the CLI consent grant/revoke evidence).
func TestAgentConsentCLI_GrantRevokeFrame(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: builds and launches the real CLI")
	}
	bin := buildTokenomics(t)
	dir := t.TempDir()

	// Flags precede the action (Go flag semantics stop parsing at the first
	// positional), so --dir leads.
	run := func(args ...string) string {
		full := append([]string{"agent", "consent", "--dir", dir}, args...)
		out, err := exec.Command(bin, full...).CombinedOutput()
		if err != nil {
			t.Fatalf("consent %v failed: %v\n%s", args, err, out)
		}
		return string(out)
	}

	// Default state: inventory only.
	show := run("show")
	if !strings.Contains(show, "inventory") || strings.Contains(show, "\"usage\":true") {
		t.Fatalf("default show unexpected: %s", show)
	}

	// Grant usage.
	if out := run("grant", "usage"); !strings.Contains(out, "granted: usage") {
		t.Fatalf("grant output: %s", out)
	}
	if out := run("show"); !strings.Contains(out, "usage") {
		t.Fatalf("show after grant missing usage: %s", out)
	}

	// Revoke usage.
	if out := run("revoke", "usage"); !strings.Contains(out, "revoked: usage") {
		t.Fatalf("revoke output: %s", out)
	}

	// The persisted consents.json shows usage no longer granted.
	b, err := os.ReadFile(filepath.Join(dir, "consents.json"))
	if err != nil {
		t.Fatalf("read consents.json: %v", err)
	}
	var parsed struct {
		Grants map[string]bool `json:"grants"`
	}
	if err := json.Unmarshal(b, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Grants["usage"] {
		t.Fatal("usage still granted after revoke")
	}
	if !parsed.Grants["inventory"] {
		t.Fatal("inventory should remain granted")
	}
}

// TestAgentReportCLI_FiltersByConsent drives `tokenomics agent report`: with only
// inventory granted, the outbound payload contains inventory fields and ZERO
// economics/usage/skills data — the agent-side chokepoint reads consents.json
// FIRST and never places ungranted data on the wire (CONSENT-001).
func TestAgentReportCLI_FiltersByConsent(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: builds and launches the real CLI")
	}
	bin := buildTokenomics(t)
	dir := t.TempDir()

	// Candidate fields the collector WOULD have produced, spanning every scope plus
	// a NEVER-tier secret. Only inventory is consented (the default), so only
	// inventory fields may survive.
	cand := map[string]any{
		"inventory.system.os":    "darwin",
		"inventory.system.arch":  "arm64",
		"economics.rating.score": 91,
		"usage.records.total":    123456,
		"skills.list.name":       "token-budget",
		"secret.api_key":         "sk-should-never-leak",
	}
	fieldsFile := filepath.Join(dir, "candidate.json")
	b, _ := json.Marshal(cand)
	if err := os.WriteFile(fieldsFile, b, 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(bin, "agent", "report", "--dir", dir, "--fields-file", fieldsFile).CombinedOutput()
	if err != nil {
		t.Fatalf("agent report failed: %v\n%s", err, out)
	}
	var payload struct {
		Consulted []string       `json:"consents_consulted"`
		Fields    map[string]any `json:"fields"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatalf("parse payload: %v\n%s", err, out)
	}
	// consents.json was consulted and reports inventory-only.
	if len(payload.Consulted) != 1 || payload.Consulted[0] != "inventory" {
		t.Fatalf("consents_consulted = %v, want [inventory]", payload.Consulted)
	}
	// Inventory survives; everything else is stripped.
	if payload.Fields["inventory.system.os"] != "darwin" {
		t.Fatal("granted inventory field missing from outbound payload")
	}
	for _, k := range []string{"economics.rating.score", "usage.records.total", "skills.list.name", "secret.api_key"} {
		if _, ok := payload.Fields[k]; ok {
			t.Fatalf("ungranted/NEVER field %q crossed the wire (CONSENT-001 violated)", k)
		}
	}
}

// TestAgentEnrollCLI_OptInConsentDefaultsOff enrolls via the real CLI against a
// real server and asserts the resulting server-side consent state has inventory
// granted (enroll-implied) and every opt-in scope OFF (CONSENT-003).
func TestAgentEnrollCLI_OptInConsentDefaultsOff(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: builds and launches the real CLI")
	}
	bin := buildTokenomics(t)
	ts, m, pin := enrollTestServer(t)
	seedToken(t, m, "consent-token-1")
	outDir := filepath.Join(t.TempDir(), "agent")

	cmd := exec.Command(bin, "agent", "enroll",
		"--token", "consent-token-1", "--server", ts.URL, "--pin", pin, "--name", "consent-box", "--dir", outDir)
	cmd.Env = append(os.Environ(), "TOKENOMICS_NO_KEYCHAIN=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("enroll failed: %v\n%s", err, out)
	}

	// Find the freshly enrolled dev in the server store.
	devs, err := m.Devs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var devID string
	for _, d := range devs {
		if d.Name == "consent-box" {
			devID = d.DevID
		}
	}
	if devID == "" {
		t.Fatal("enrolled device not found in store")
	}

	// inventory granted; every opt-in scope OFF (CONSENT-003).
	if ok, _ := m.HasConsent(context.Background(), devID, store.ScopeInventory); !ok {
		t.Fatal("inventory not granted at enrollment (enroll-implied)")
	}
	for _, s := range []string{store.ScopeEconomics, store.ScopeUsage, store.ScopeSkillsList, store.ScopeSkillsContent} {
		if ok, _ := m.HasConsent(context.Background(), devID, s); ok {
			t.Fatalf("opt-in scope %q granted at enrollment; must default OFF", s)
		}
	}
}
