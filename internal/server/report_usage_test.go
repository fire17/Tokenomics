package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"tokenomics/internal/store"
)

// reportSubWithUsage builds a POST /v1/report submission carrying a top-level
// `usage` array (the structured per-model rows) — the shape crBody omits.
func reportSubWithUsage(gen time.Time, usage []map[string]any) []byte {
	sub := map[string]any{
		"report": map[string]any{
			"schema_version": "cr2",
			"generated_at":   gen.UTC().Format(time.RFC3339Nano),
			"policy":         map[string]any{"version": 2},
		},
		"usage": usage,
	}
	b, _ := json.Marshal(sub)
	return b
}

func findDevReport(t *testing.T, h *rHarness, devID string, gen time.Time) store.Report {
	t.Helper()
	rows, err := h.fx.Store.DevReports(context.Background(), devID)
	if err != nil {
		t.Fatalf("DevReports %s: %v", devID, err)
	}
	for _, r := range rows {
		if r.GeneratedAt.Equal(gen) {
			return r
		}
	}
	t.Fatalf("no stored report for %s at %s", devID, gen)
	return store.Report{}
}

// TestReport_UsageRows_StoredWhenConsented_StrippedWhenNot proves the ingest gate
// on the structured `usage` array (mirrors the fields consent re-check): a
// usage-consenting device (dev-alice) has its per-model rows persisted into
// store.Report.Usage; a device without the grant (dev-bob) has the identical rows
// dropped at ingest — client filtering is never the sole gate (PRIV-001).
func TestReport_UsageRows_StoredWhenConsented_StrippedWhenNot(t *testing.T) {
	h := newReportHarness(t)
	gzHdr := map[string]string{"Content-Encoding": "gzip"}
	usage := []map[string]any{
		{"model": "claude-opus-4-8", "input_tokens": 4000, "output_tokens": 2000, "cache_read_tokens": 1500},
	}

	// dev-alice grants usage → rows persist verbatim.
	genA := time.Date(2026, 7, 9, 10, 0, 0, 0, time.UTC)
	resp := h.agent(t, "POST", "/v1/report", "dev-alice", gzHdr, gz(reportSubWithUsage(genA, usage)))
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("alice ingest = %d, want 204", resp.StatusCode)
	}
	resp.Body.Close()
	repA := findDevReport(t, h, "dev-alice", genA)
	if len(repA.Usage) != 1 {
		t.Fatalf("alice stored Usage = %+v, want 1 row", repA.Usage)
	}
	got := repA.Usage[0]
	if got.Model != "claude-opus-4-8" || got.InputTokens != 4000 || got.OutputTokens != 2000 || got.CacheReadTokens != 1500 {
		t.Fatalf("alice usage row = %+v, want verbatim", got)
	}

	// dev-bob does NOT grant usage → identical rows stripped at ingest.
	genB := time.Date(2026, 7, 9, 11, 0, 0, 0, time.UTC)
	resp = h.agent(t, "POST", "/v1/report", "dev-bob", gzHdr, gz(reportSubWithUsage(genB, usage)))
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("bob ingest = %d, want 204", resp.StatusCode)
	}
	resp.Body.Close()
	repB := findDevReport(t, h, "dev-bob", genB)
	if len(repB.Usage) != 0 {
		t.Fatalf("bob stored Usage = %+v, want none (no usage consent)", repB.Usage)
	}
}

// TestReport_UsageRows_FeedFleetTimeseries is the end-to-end proof: a live-shaped
// report POSTed through the real POST /v1/report handler (not a direct store seed)
// carrying per-model rows makes GET /v1/fleet/usage/timeseries populate by_model
// with a server-DERIVED cost — the upgrade from a thin scalar level to a true
// per-model series (the whole point of populating the rows on the agent side).
func TestReport_UsageRows_FeedFleetTimeseries(t *testing.T) {
	h := newReportHarness(t)
	gzHdr := map[string]string{"Content-Encoding": "gzip"}
	gen := time.Date(2026, 7, 9, 10, 0, 0, 0, time.UTC)
	model := "claude-opus-4-8"

	resp := h.agent(t, "POST", "/v1/report", "dev-alice", gzHdr, gz(reportSubWithUsage(gen, []map[string]any{
		{"model": model, "input_tokens": 4000, "output_tokens": 2000},
	})))
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("ingest = %d, want 204", resp.StatusCode)
	}
	resp.Body.Close()

	// Tight window around the sample day isolates it from the fixture's base report.
	r := h.admin(t, "GET",
		"/v1/fleet/usage/timeseries?from=2026-07-09T00:00:00Z&to=2026-07-09T23:59:59Z&bucket=day",
		"Admin", "admin-1", nil, nil)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("timeseries = %d, want 200", r.StatusCode)
	}
	var out tsResp
	if err := json.NewDecoder(r.Body).Decode(&out); err != nil {
		t.Fatalf("decode timeseries: %v", err)
	}
	r.Body.Close()

	var row *tsRespModel
	for i := range out.Series {
		for j := range out.Series[i].ByModel {
			if out.Series[i].ByModel[j].Model == model {
				row = &out.Series[i].ByModel[j]
			}
		}
	}
	if row == nil {
		t.Fatalf("by_model never carried %s from the live push: %+v", model, out.Series)
	}
	if row.TotalTokens != 6000 {
		t.Fatalf("%s total_tokens = %d, want 6000", model, row.TotalTokens)
	}
	if row.Cost == nil || row.Cost.Amount <= 0 || row.Cost.Currency != "USD" {
		t.Fatalf("%s cost = %+v, want derived USD > 0", model, row.Cost)
	}
}
