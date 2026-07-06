package server_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"tokenomics/internal/store"
)

// ---- PRIV-001: usage cost is server-DERIVED, not a ReportField -------------

func TestPriv_FleetUsage_DerivesCost_RevokeRemovesIt(t *testing.T) {
	h := newReportHarness(t)
	ctx := context.Background()
	gen := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)

	// dev-alice grants usage (fixture). Ingest a usage report carrying ONLY tokens
	// (no cost field anywhere — cost is never sent).
	usage := []store.UsageRow{{Model: "claude-opus-4-8", InputTokens: 1_000_000, OutputTokens: 500_000}}
	resp := h.agent(t, "POST", "/v1/report", "dev-alice", nil,
		usageSubmission(gen, "r", map[string]any{"usage.records.total": 1_500_000}, usage, nil, nil))
	resp.Body.Close()

	// GET /v1/fleet/usage returns a server-DERIVED cost > 0 for the tokens.
	out := respMap(t, h.admin(t, "GET", "/v1/fleet/usage", "Admin", "admin-1", nil, nil))
	cost, _ := out["cost"].(map[string]any)
	amt, _ := cost["amount"].(float64)
	if amt <= 0 {
		t.Fatalf("derived fleet cost = %v, want > 0 (server-derived from usage tokens)", amt)
	}
	if cost["currency"] != "USD" {
		t.Fatalf("currency = %v, want USD", cost["currency"])
	}
	// by_model carries the derived per-model cost.
	byModel, _ := out["by_model"].([]any)
	if len(byModel) == 0 {
		t.Fatal("by_model empty; expected the opus row")
	}
	row0, _ := byModel[0].(map[string]any)
	rowCost, _ := row0["cost"].(map[string]any)
	if a, _ := rowCost["amount"].(float64); a <= 0 {
		t.Fatalf("by_model cost = %v, want > 0", a)
	}

	// The stored report never carries a cost field — only tokens (derivation, not
	// collection).
	r, _ := devReportAt(t, h, "dev-alice", gen)
	for k := range r.Fields {
		if k == "usage.cost" || k == "economics.cost" || k == "cost" {
			t.Fatalf("a cost field %q was persisted — cost must be derived, never stored/sent", k)
		}
	}

	// Revoking usage removes that device's tokens → derived cost drops to 0.
	if _, err := h.fx.Store.RevokeConsent(ctx, "dev-alice", store.ScopeUsage, "dev:dev-alice"); err != nil {
		t.Fatal(err)
	}
	out2 := respMap(t, h.admin(t, "GET", "/v1/fleet/usage", "Admin", "admin-1", nil, nil))
	cost2, _ := out2["cost"].(map[string]any)
	if a, _ := cost2["amount"].(float64); a != 0 {
		t.Fatalf("cost after usage revoke = %v, want 0 (consent gates derivation)", a)
	}
}

// ---- PRIV-002: hostname reaches the store only under inventory consent -----

func TestPriv_HostnameRedactedWithoutInventoryConsent(t *testing.T) {
	h := newReportHarness(t)
	ctx := context.Background()

	// A fresh device with NO consent at all (not even inventory).
	if _, err := h.fx.Store.CreateDev(ctx, store.Dev{DevID: "dev-ph", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	gen := time.Date(2026, 7, 3, 13, 0, 0, 0, time.UTC)
	host := map[string]any{"hostname": "secret-laptop", "os": "darwin", "arch": "arm64"}

	// Report a hostname without inventory consent → NOT persisted (PRIV-002).
	resp := h.agent(t, "POST", "/v1/report", "dev-ph", nil,
		usageSubmission(gen, "r", map[string]any{"inventory.hostname": "secret-laptop"}, nil, nil, host))
	resp.Body.Close()
	d, _ := h.fx.Store.Dev(ctx, "dev-ph")
	if d.Hostname != "" {
		t.Fatalf("hostname %q reached the store without inventory consent (PRIV-002)", d.Hostname)
	}
	// Inventory read redacts to dev_id (no hostname field).
	inv := respMap(t, h.admin(t, "GET", "/v1/inventory/dev-ph", "Admin", "admin-1", nil, nil))
	if inv["dev_id"] != "dev-ph" {
		t.Fatalf("inventory read missing dev_id substitution, got %v", inv["dev_id"])
	}
	if f, _ := inv["fields"].(map[string]any); f["inventory.hostname"] != nil {
		t.Fatal("hostname surfaced without inventory consent")
	}

	// Grant inventory → a subsequent report DOES persist + surface the hostname.
	if err := h.fx.Store.GrantConsent(ctx, "dev-ph", store.ScopeInventory); err != nil {
		t.Fatal(err)
	}
	gen2 := gen.Add(time.Hour)
	resp2 := h.agent(t, "POST", "/v1/report", "dev-ph", nil,
		usageSubmission(gen2, "r", map[string]any{"inventory.hostname": "secret-laptop"}, nil, nil, host))
	resp2.Body.Close()
	d2, _ := h.fx.Store.Dev(ctx, "dev-ph")
	if d2.Hostname != "secret-laptop" {
		t.Fatalf("hostname not persisted under inventory consent: %q", d2.Hostname)
	}
	inv2 := respMap(t, h.admin(t, "GET", "/v1/inventory/dev-ph", "Admin", "admin-1", nil, nil))
	if f, _ := inv2["fields"].(map[string]any); f["inventory.hostname"] != "secret-laptop" {
		t.Fatalf("hostname not surfaced under inventory consent: %v", f["inventory.hostname"])
	}
}

// ---- PRIV-003: skills.list and skills.content gate independently -----------

func TestPriv_SkillsListAndContentIndependent(t *testing.T) {
	h := newReportHarness(t)

	// dev-carol grants inventory + skills.list but NOT skills.content (fixture).
	// The roster (name+sha) ingests fine.
	gen := time.Date(2026, 7, 3, 14, 0, 0, 0, time.UTC)
	blob := []byte("# skill: independent\ncontent\n")
	sum := sha256.Sum256(blob)
	sha := hex.EncodeToString(sum[:])
	roster := []map[string]string{{"name": "independent", "harness": "claude", "sha256": sha}}
	sub := map[string]any{
		"report": map[string]any{
			"schema_version": "cr2",
			"generated_at":   gen.UTC().Format(time.RFC3339Nano),
			"policy":         map[string]any{"version": 2, "rev": "r"},
			"summary":        map[string]any{"total": 1},
		},
		"fields": map[string]any{"skills.list.name": "independent", "skills.list.sha256": sha},
		"skills": roster,
	}
	body, _ := json.Marshal(sub)
	resp := h.agent(t, "POST", "/v1/report", "dev-carol", nil, body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("roster ingest = %d, want 200", resp.StatusCode)
	}
	// The roster (skills.list) fields are stored (skills.list is granted).
	r, ok := devReportAt(t, h, "dev-carol", gen)
	if !ok || r.Fields["skills.list.name"] == nil {
		t.Fatal("skills.list roster field not stored despite skills.list consent")
	}
	resp.Body.Close()

	// Content upload is REFUSED without skills.content consent (403) — the roster
	// consent does NOT authorize content.
	up := h.agent(t, "PUT", "/v1/skills/"+sha, "dev-carol", nil, blob)
	if up.StatusCode != http.StatusForbidden {
		t.Fatalf("content upload without skills.content = %d, want 403", up.StatusCode)
	}
	up.Body.Close()

	// Granting the SEPARATE skills.content scope permits the blob.
	if err := h.fx.Store.GrantConsent(context.Background(), "dev-carol", store.ScopeSkillsContent); err != nil {
		t.Fatal(err)
	}
	up2 := h.agent(t, "PUT", "/v1/skills/"+sha, "dev-carol", nil, blob)
	if up2.StatusCode != http.StatusCreated {
		t.Fatalf("content upload after skills.content grant = %d, want 201", up2.StatusCode)
	}
	up2.Body.Close()
}
