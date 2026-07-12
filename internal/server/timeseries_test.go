package server_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"tokenomics/internal/store"
)

// ---- GET /v1/fleet/usage/timeseries (fleet usage time series) ---------------
//
// The series is DERIVED from retained report history: for each usage-consenting
// device the LATEST report within a bucket is its sampled state, summed across the
// fleet, with cost DERIVED server-side (PRIV-001). These tests pin explicit
// ?from/?to so the assertions are clock-independent.

type tsMoney struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

type tsRespModel struct {
	Model       string   `json:"model"`
	TotalTokens int64    `json:"total_tokens"`
	Cost        *tsMoney `json:"cost"`
}

type tsRespBucket struct {
	BucketStart time.Time     `json:"bucket_start"`
	TotalTokens int64         `json:"total_tokens"`
	Cost        *tsMoney      `json:"cost"`
	ByModel     []tsRespModel `json:"by_model"`
}

type tsResp struct {
	Series   []tsRespBucket `json:"series"`
	From     time.Time      `json:"from"`
	To       time.Time      `json:"to"`
	Bucket   string         `json:"bucket"`
	Metric   string         `json:"metric"`
	Coverage struct {
		Status string     `json:"status"`
		Since  *time.Time `json:"since"`
	} `json:"coverage"`
	Total      int    `json:"total"`
	NextCursor string `json:"next_cursor"`
}

// seedTSDev creates a usage-consenting device (unless consent=false) and upserts a
// report at gen carrying the given per-model usage rows (nil ⇒ a thin report whose
// only usage signal is the scalar total field).
func seedTSDev(t *testing.T, h *harness, devID string, consent bool, gen time.Time, usage []store.UsageRow, scalarTotal int64) {
	t.Helper()
	ctx := context.Background()
	if _, err := h.fx.Store.CreateDev(ctx, store.Dev{DevID: devID, Status: "active"}); err != nil {
		t.Fatalf("create dev %s: %v", devID, err)
	}
	if consent {
		if err := h.fx.Store.GrantConsent(ctx, devID, store.ScopeUsage); err != nil {
			t.Fatalf("grant usage %s: %v", devID, err)
		}
	}
	rep := store.Report{
		DevID:       devID,
		GeneratedAt: gen,
		Usage:       usage,
		Fields:      map[string]any{"usage.records.total": scalarTotal},
	}
	if _, err := h.fx.Store.UpsertReport(ctx, rep); err != nil {
		t.Fatalf("upsert report %s: %v", devID, err)
	}
}

func getTS(t *testing.T, h *harness, query string) (*http.Response, tsResp) {
	t.Helper()
	resp := h.req(t, "GET", "/v1/fleet/usage/timeseries"+query, "Admin", "admin-1", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("timeseries %s = %d, want 200", query, resp.StatusCode)
	}
	var out tsResp
	decodeBody(t, resp, &out)
	return resp, out
}

// TestTimeseries_RBAC: unauth → 401; a Viewer (CapReadFleet) reads it; the
// aggregate-only series is auditor-safe, so an Auditor reads it too.
func TestTimeseries_RBAC(t *testing.T) {
	h := newHarness(t)

	un := h.req(t, "GET", "/v1/fleet/usage/timeseries", "", "", nil)
	if un.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth = %d, want 401", un.StatusCode)
	}
	un.Body.Close()

	for _, role := range []string{"Viewer", "Auditor", "Admin"} {
		r := h.req(t, "GET", "/v1/fleet/usage/timeseries", role, "sub-1", nil)
		if r.StatusCode != http.StatusOK {
			t.Fatalf("%s = %d, want 200", role, r.StatusCode)
		}
		r.Body.Close()
	}
}

// TestTimeseries_BucketsCoverageByModel exercises the core roll-up: day bucketing,
// latest-per-bucket dedupe (no double count of same-day re-sends), fleet token sum,
// per-model breakdown + derived cost, no-consent exclusion, and honest coverage.
func TestTimeseries_BucketsCoverageByModel(t *testing.T) {
	h := newHarness(t)
	h.fx.ClearFleet()

	day1 := time.Date(2026, 7, 3, 8, 0, 0, 0, time.UTC)
	day1late := time.Date(2026, 7, 3, 20, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 7, 4, 9, 0, 0, 0, time.UTC)
	opus := "claude-opus-4-8"

	// dev-a: an early day-1 sample (999 tokens) SUPERSEDED by a later day-1 sample
	// (1500 tokens) — only the latest may count. Plus a day-2 sample (3000).
	seedTSDev(t, h, "dev-a", true, day1, []store.UsageRow{{Model: opus, InputTokens: 600, OutputTokens: 399}}, 999)
	seedTSDev(t, h, "dev-a", true, day1late, []store.UsageRow{{Model: opus, InputTokens: 1000, OutputTokens: 500}}, 1500)
	seedTSDev(t, h, "dev-a", true, day2, []store.UsageRow{{Model: opus, InputTokens: 2000, OutputTokens: 1000}}, 3000)
	// dev-b: a day-1 sample (150 tokens).
	seedTSDev(t, h, "dev-b", true, day1, []store.UsageRow{{Model: opus, InputTokens: 100, OutputTokens: 50}}, 150)
	// dev-c: has a day-1 report but does NOT consent to usage → contributes nothing.
	seedTSDev(t, h, "dev-c", false, day1, []store.UsageRow{{Model: opus, InputTokens: 9999, OutputTokens: 9999}}, 19998)

	_, out := getTS(t, h, "?from=2026-07-01&to=2026-07-05&bucket=day")

	if out.Metric != "sampled" {
		t.Errorf("metric = %q, want sampled", out.Metric)
	}
	if out.Bucket != "day" {
		t.Errorf("bucket = %q, want day", out.Bucket)
	}
	if len(out.Series) != 2 {
		t.Fatalf("series len = %d, want 2 (%+v)", len(out.Series), out.Series)
	}
	// Day 1: dev-a latest (1500) + dev-b (150) = 1650. dev-c excluded; the early
	// dev-a 999 sample superseded.
	b1 := out.Series[0]
	if !b1.BucketStart.Equal(time.Date(2026, 7, 3, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("bucket[0] start = %s, want 2026-07-03T00:00:00Z", b1.BucketStart)
	}
	if b1.TotalTokens != 1650 {
		t.Errorf("day1 total = %d, want 1650 (dedupe/exclusion failed)", b1.TotalTokens)
	}
	if len(b1.ByModel) != 1 || b1.ByModel[0].Model != opus {
		t.Fatalf("day1 by_model = %+v, want single opus row", b1.ByModel)
	}
	if b1.ByModel[0].TotalTokens != 1650 {
		t.Errorf("day1 opus tokens = %d, want 1650", b1.ByModel[0].TotalTokens)
	}
	if b1.Cost == nil || b1.Cost.Amount <= 0 || b1.Cost.Currency != "USD" {
		t.Errorf("day1 cost = %+v, want derived USD > 0", b1.Cost)
	}
	// Day 2: dev-a only, 3000.
	if out.Series[1].TotalTokens != 3000 {
		t.Errorf("day2 total = %d, want 3000", out.Series[1].TotalTokens)
	}

	// Coverage: earliest retained report is day1 08:00 > from (Jul 1) → partial.
	if out.Coverage.Status != "partial" {
		t.Errorf("coverage = %q, want partial", out.Coverage.Status)
	}
	if out.Coverage.Since == nil || !out.Coverage.Since.Equal(day1) {
		t.Errorf("coverage.since = %v, want %s", out.Coverage.Since, day1)
	}

	// Same store, from == earliest ⇒ complete (history reaches back to the window).
	_, out2 := getTS(t, h, "?from=2026-07-03T08:00:00Z&to=2026-07-05&bucket=day")
	if out2.Coverage.Status != "complete" {
		t.Errorf("coverage(from=earliest) = %q, want complete", out2.Coverage.Status)
	}
}

// TestTimeseries_ThinReportScalarFallback: a usage-consenting device whose report
// carries NO per-model rows still contributes its consented scalar token total, but
// that portion cannot be priced (no model) — so cost/by_model are OMITTED, never
// fabricated.
func TestTimeseries_ThinReportScalarFallback(t *testing.T) {
	h := newHarness(t)
	h.fx.ClearFleet()

	gen := time.Date(2026, 7, 6, 12, 0, 0, 0, time.UTC)
	seedTSDev(t, h, "dev-thin", true, gen, nil, 777)

	_, out := getTS(t, h, "?from=2026-07-06&to=2026-07-07&bucket=day")
	if len(out.Series) != 1 {
		t.Fatalf("series len = %d, want 1", len(out.Series))
	}
	b := out.Series[0]
	if b.TotalTokens != 777 {
		t.Errorf("thin total = %d, want 777", b.TotalTokens)
	}
	if b.Cost != nil {
		t.Errorf("thin cost = %+v, want nil (unpriceable scalar)", b.Cost)
	}
	if len(b.ByModel) != 0 {
		t.Errorf("thin by_model = %+v, want empty", b.ByModel)
	}
}

// TestTimeseries_ETagAnd304: the response carries a content ETag; a conditional GET
// with the matching If-None-Match short-circuits to 304.
func TestTimeseries_ETagAnd304(t *testing.T) {
	h := newHarness(t)
	h.fx.ClearFleet()
	seedTSDev(t, h, "dev-e", true,
		time.Date(2026, 7, 3, 8, 0, 0, 0, time.UTC),
		[]store.UsageRow{{Model: "claude-opus-4-8", InputTokens: 10, OutputTokens: 5}}, 15)

	resp := h.req(t, "GET", "/v1/fleet/usage/timeseries?from=2026-07-01&to=2026-07-05", "Admin", "admin-1", nil)
	etag := resp.Header.Get("ETag")
	resp.Body.Close()
	if etag == "" {
		t.Fatal("no ETag on timeseries response")
	}

	r, err := http.NewRequest("GET", h.ts.URL+"/v1/fleet/usage/timeseries?from=2026-07-01&to=2026-07-05", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("X-Dev-Role", "Admin")
	r.Header.Set("X-Dev-Sub", "admin-1")
	r.Header.Set("If-None-Match", etag)
	cond, err := h.ts.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer cond.Body.Close()
	if cond.StatusCode != http.StatusNotModified {
		t.Fatalf("conditional GET = %d, want 304", cond.StatusCode)
	}
}

// TestTimeseries_Pagination: ?limit= pages the bucket list additively — the default
// (no ?limit=) is the full series, a ?limit=1 caller gets one bucket plus a
// next_cursor while total still describes the full set.
func TestTimeseries_Pagination(t *testing.T) {
	h := newHarness(t)
	h.fx.ClearFleet()
	opus := "claude-opus-4-8"
	for i, day := range []int{3, 4, 5} {
		seedTSDev(t, h, "dev-p"+string(rune('a'+i)), true,
			time.Date(2026, 7, day, 8, 0, 0, 0, time.UTC),
			[]store.UsageRow{{Model: opus, InputTokens: 10, OutputTokens: 5}}, 15)
	}

	_, full := getTS(t, h, "?from=2026-07-01&to=2026-07-07&bucket=day")
	if len(full.Series) != 3 || full.Total != 3 {
		t.Fatalf("full series len=%d total=%d, want 3/3", len(full.Series), full.Total)
	}
	if full.NextCursor != "" {
		t.Errorf("full next_cursor = %q, want empty", full.NextCursor)
	}

	_, page := getTS(t, h, "?from=2026-07-01&to=2026-07-07&bucket=day&limit=1")
	if len(page.Series) != 1 {
		t.Fatalf("page len = %d, want 1", len(page.Series))
	}
	if page.Total != 3 {
		t.Errorf("page total = %d, want 3 (full-set descriptor)", page.Total)
	}
	if page.NextCursor == "" {
		t.Error("page next_cursor empty, want a cursor")
	}
}
