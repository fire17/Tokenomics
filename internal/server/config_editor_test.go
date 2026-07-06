package server_test

// Server-surface tests for the SPA config editor (VAL-CONFIG-002/003/010/012/013/
// 014/015/016): content-addressed save+dedupe, rev delete, and the server-authored
// preview (structured PolicyDiff + shared-core FleetDelta + affected + spend caveat).

import (
	"encoding/json"
	"testing"
	"time"

	"tokenomics/internal/core/engine"
)

type saveConfigResp struct {
	ID       string `json:"id"`
	ConfigID string `json:"config_id"`
	Rev      string `json:"rev"`
	Created  bool   `json:"created"`
}

type configListResp struct {
	ConfigRevs []struct {
		ID           string          `json:"id"`
		ConfigID     string          `json:"config_id"`
		Rev          string          `json:"rev"`
		Name         string          `json:"name"`
		Policy       json.RawMessage `json:"policy"`
		IsOrgDefault bool            `json:"is_org_default"`
	} `json:"config_revs"`
	OrgDefaultID string `json:"org_default_id"`
}

func saveConfig(t *testing.T, h *harness, name, policyJSON string) saveConfigResp {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"name": name, "policy": json.RawMessage(policyJSON)})
	resp := h.req(t, "POST", "/v1/configs", "Admin", "admin-1", body)
	var out saveConfigResp
	decodeBody(t, resp, &out)
	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		t.Fatalf("POST /v1/configs = %d, want 200/201", resp.StatusCode)
	}
	out.Created = resp.StatusCode == 201
	return out
}

// VAL-CONFIG-002: save is content-addressed and dedupes.
func TestConfig_SaveContentHashDedupe(t *testing.T) {
	h := newHarness(t)
	pol := `{"version":2,"tools":[{"id":"plan-arbitrage","state":"required"}]}`

	first := saveConfig(t, h, "A", pol)
	if !first.Created || first.ID == "" {
		t.Fatalf("first save = %+v, want created with an id", first)
	}

	// Byte-identical save → SAME id, not a duplicate rev (200, created=false).
	body, _ := json.Marshal(map[string]any{"name": "A-again", "policy": json.RawMessage(pol)})
	resp := h.req(t, "POST", "/v1/configs", "Admin", "admin-1", body)
	if resp.StatusCode != 200 {
		t.Fatalf("dedupe save = %d, want 200 (not a new 201)", resp.StatusCode)
	}
	var dup saveConfigResp
	decodeBody(t, resp, &dup)
	if dup.ID != first.ID {
		t.Fatalf("dedupe id = %q, want same as first %q", dup.ID, first.ID)
	}

	// Semantically-identical but whitespace/key-order different → still same id.
	reordered := `{"tools":[{"state":"required","id":"plan-arbitrage"}],  "version":2}`
	same := saveConfig(t, h, "reordered", reordered)
	if same.ID != first.ID {
		t.Fatalf("canonical dedupe id = %q, want same as %q", same.ID, first.ID)
	}

	// A DIFFERENT policy → distinct id.
	other := saveConfig(t, h, "B", `{"version":2,"tools":[{"id":"nexus","state":"required"}]}`)
	if !other.Created || other.ID == first.ID {
		t.Fatalf("distinct policy id = %q, want a new id (was %q)", other.ID, first.ID)
	}
}

// VAL-CONFIG-003: a rev can be deleted (204) and leaves the list; unknown → 404.
func TestConfig_DeleteRev(t *testing.T) {
	h := newHarness(t)
	saved := saveConfig(t, h, "todelete", `{"version":2,"tools":[{"id":"choreo","state":"required"}]}`)

	// It is in config_revs.
	if !revInList(t, h, saved.ID) {
		t.Fatalf("saved rev %q not in config_revs", saved.ID)
	}

	resp := h.req(t, "DELETE", "/v1/configs/"+saved.ID, "Admin", "admin-1", nil)
	if resp.StatusCode != 204 {
		t.Fatalf("delete = %d, want 204", resp.StatusCode)
	}
	if revInList(t, h, saved.ID) {
		t.Fatalf("deleted rev %q still in config_revs", saved.ID)
	}

	// A second delete → 404.
	resp = h.req(t, "DELETE", "/v1/configs/"+saved.ID, "Admin", "admin-1", nil)
	if resp.StatusCode != 404 {
		t.Fatalf("delete-unknown = %d, want 404", resp.StatusCode)
	}

	// The singleton clear path is NOT shadowed by DELETE /v1/configs/{id}.
	resp = h.req(t, "DELETE", "/v1/configs/default", "Admin", "admin-1", nil)
	if resp.StatusCode != 202 {
		t.Fatalf("DELETE /v1/configs/default = %d, want 202 (four-eyes), not the {id} delete", resp.StatusCode)
	}
}

// VAL-CONFIG-001: the org-default rev is marked, matching org_default_id.
func TestConfig_ListMarksOrgDefault(t *testing.T) {
	h := newHarness(t)
	list := listConfigRevs(t, h)
	// The default seed sets no org default (org_default_id empty) until promoted.
	if list.OrgDefaultID != "" {
		// If a default IS set, exactly the matching entry must carry the flag.
		var marked int
		for _, e := range list.ConfigRevs {
			if e.IsOrgDefault {
				marked++
				if e.ID != list.OrgDefaultID {
					t.Fatalf("marked entry id %q != org_default_id %q", e.ID, list.OrgDefaultID)
				}
			}
		}
		if marked != 1 {
			t.Fatalf("marked org-default entries = %d, want 1", marked)
		}
	}
	if len(list.ConfigRevs) == 0 {
		t.Fatal("config_revs empty; seeded cfg-baseline should list revs")
	}
}

// VAL-CONFIG-010/012/013/014/016: the preview ships a structured diff + a
// spend-weighted FleetDelta with per-dev ratios, the VERBATIM formula, an affected
// count, and a non-neutral aggregate.
func TestPreview_StructuredDiffAndFleetDelta(t *testing.T) {
	h := newHarness(t)
	h.fx.SeedPreviewSpend() // consented per-dev usage → real weights

	desired := `{"version":2,"tools":[` +
		`{"id":"plan-arbitrage","state":"required"},` +
		`{"id":"codex-utilization","state":"required"},` +
		`{"id":"auto-compaction","state":"required"}]}`
	body, _ := json.Marshal(map[string]any{"policy": json.RawMessage(desired)})

	resp := h.req(t, "POST", "/v1/configs/new/preview", "Admin", "admin-1", body)
	if resp.StatusCode != 200 {
		t.Fatalf("preview = %d, want 200", resp.StatusCode)
	}
	var pv previewBody
	decodeBody(t, resp, &pv)

	// Structured diff, grouped (not a text diff).
	if len(pv.Diff.Groups) == 0 {
		t.Fatal("preview diff has no groups")
	}
	foundRec := false
	for _, g := range pv.Diff.Groups {
		if g.Kind == "rec" && len(g.Entries) > 0 {
			foundRec = true
		}
	}
	if !foundRec {
		t.Fatalf("no populated rec group in diff: %+v", pv.Diff.Groups)
	}

	// Per-dev ratios exist and the formula is VERBATIM the shared-core string.
	if len(pv.FleetDelta.PerDev) == 0 {
		t.Fatal("fleet_delta.per_dev empty")
	}
	if want := engine.FleetDelta(nil).Formula; pv.FleetDelta.Formula != want {
		t.Fatalf("formula not verbatim:\n got=%q\nwant=%q", pv.FleetDelta.Formula, want)
	}
	// Spend present, a real move → aggregate != 1 and affected == per-dev movers.
	if !pv.HasSpend {
		t.Fatal("has_spend=false despite SeedPreviewSpend")
	}
	if pv.FleetDelta.Aggregate == 1.0 {
		t.Fatalf("aggregate = 1.0, want a non-neutral ratio for a real policy move")
	}
	movers := 0
	for _, d := range pv.FleetDelta.PerDev {
		if d.Ratio != 1.0 {
			movers++
		}
	}
	if pv.Affected != movers || pv.Affected == 0 {
		t.Fatalf("affected = %d, want %d (per-dev movers)", pv.Affected, movers)
	}
}

// VAL-CONFIG-015: with no spend data the preview flags has_spend=false + a caveat,
// never a misleading zero.
func TestPreview_NoSpendCaveat(t *testing.T) {
	h := newHarness(t) // default seed → no consented usage rows
	desired := `{"version":2,"tools":[{"id":"nexus","state":"required"}]}`
	body, _ := json.Marshal(map[string]any{"policy": json.RawMessage(desired)})
	resp := h.req(t, "POST", "/v1/configs/new/preview", "Admin", "admin-1", body)
	var pv previewBody
	decodeBody(t, resp, &pv)
	if pv.HasSpend {
		t.Fatal("has_spend=true on a fleet with no consented usage")
	}
	if pv.Caveat == "" {
		t.Fatal("no-spend caveat missing")
	}
}

// VAL-CONFIG scale evidence: preview over 500 devs stays within the server budget.
func TestPreview_500DevBudget(t *testing.T) {
	h := newHarness(t)
	h.fx.ScaleDevs(505) // ≥500 ACTIVE devs (one seeded dev is stale)
	h.fx.SeedPreviewSpend()
	desired := `{"version":2,"tools":[{"id":"plan-arbitrage","state":"required"},{"id":"auto-compaction","state":"required"}]}`
	body, _ := json.Marshal(map[string]any{"policy": json.RawMessage(desired)})

	start := time.Now()
	resp := h.req(t, "POST", "/v1/configs/new/preview", "Admin", "admin-1", body)
	elapsed := time.Since(start)
	if resp.StatusCode != 200 {
		t.Fatalf("preview@500 = %d, want 200", resp.StatusCode)
	}
	var pv previewBody
	decodeBody(t, resp, &pv)
	if len(pv.FleetDelta.PerDev) < 500 {
		t.Fatalf("per_dev rows = %d, want >=500", len(pv.FleetDelta.PerDev))
	}
	// Generous ceiling (round-trip incl. TLS); the compute itself is well under 300ms.
	if elapsed > 900*time.Millisecond {
		t.Fatalf("preview@500 round-trip = %v, want < 900ms", elapsed)
	}
	t.Logf("preview@500 devs round-trip = %v, per_dev rows = %d", elapsed, len(pv.FleetDelta.PerDev))
}

// ---- helpers ----------------------------------------------------------------

type previewBody struct {
	SchemaVersion string `json:"schema_version"`
	Diff          struct {
		Groups []struct {
			Kind    string `json:"kind"`
			Title   string `json:"title"`
			Entries []struct {
				Op string `json:"op"`
				ID string `json:"id"`
			} `json:"entries"`
		} `json:"groups"`
	} `json:"diff"`
	FleetDelta struct {
		PerDev []struct {
			DevID   string  `json:"dev_id"`
			Current float64 `json:"current"`
			Desired float64 `json:"desired"`
			Ratio   float64 `json:"ratio"`
		} `json:"per_dev"`
		Aggregate float64 `json:"aggregate"`
		Formula   string  `json:"formula"`
	} `json:"fleet_delta"`
	Affected int    `json:"affected"`
	HasSpend bool   `json:"has_spend"`
	Caveat   string `json:"caveat"`
}

func listConfigRevs(t *testing.T, h *harness) configListResp {
	t.Helper()
	resp := h.req(t, "GET", "/v1/configs", "Admin", "admin-1", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("list configs = %d", resp.StatusCode)
	}
	var out configListResp
	decodeBody(t, resp, &out)
	return out
}

func revInList(t *testing.T, h *harness, id string) bool {
	for _, e := range listConfigRevs(t, h).ConfigRevs {
		if e.ID == id {
			return true
		}
	}
	return false
}
