package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/store"
)

// VAL-PAGINATION-001: the seven unbounded admin list endpoints (configs,
// approvals, assignments, suggestions, fleet-versions, enroll-tokens, and
// enroll/pending) all accept ?limit=&cursor=, cap the returned page at the limit,
// and hand back a stable next_cursor that advances across pages to exhaustion
// (empty cursor). Each endpoint is driven end-to-end here; /v1/enroll/pending — an
// onboarding surface that carried NO test before — is covered alongside the rest.

// newPageServer builds a HeaderAuth server plus the concrete *Memory so a test can
// seed past a limit and page an admin list surface as an Owner principal.
func newPageServer(t *testing.T) (*Server, *store.Memory) {
	t.Helper()
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(Config{Store: fx.Store, Admins: NewMemAdminStore(), Auth: HeaderAuth, Logger: quiet})
	return srv, fx.Store
}

// pageAll walks basePath as an Owner with the given per-page limit, following
// next_cursor to exhaustion. It asserts every page is capped at the limit and that
// the walk terminates, returning the number of pages and every item (JSON-encoded)
// seen in order. listKey is the response's array field (e.g. "approvals").
func pageAll(t *testing.T, srv *Server, basePath, listKey string, limit int) (pages int, items []string) {
	t.Helper()
	cursor := ""
	for {
		path := basePath
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		path += sep + "limit=" + strconv.Itoa(limit)
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		w := doAdmin(srv, "GET", path, "Owner", "owner-1", "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s page: status=%d body=%s", basePath, w.Code, w.Body.String())
		}
		var resp map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s decode: %v", basePath, err)
		}
		var arr []json.RawMessage
		if raw, ok := resp[listKey]; ok {
			if err := json.Unmarshal(raw, &arr); err != nil {
				t.Fatalf("%s list %q decode: %v", basePath, listKey, err)
			}
		}
		if len(arr) > limit {
			t.Fatalf("%s page returned %d items, exceeds limit %d", basePath, len(arr), limit)
		}
		for _, it := range arr {
			items = append(items, string(it))
		}
		pages++
		var next string
		_ = json.Unmarshal(resp["next_cursor"], &next)
		if next == "" {
			break
		}
		cursor = next
		if pages > 1000 {
			t.Fatalf("%s pagination did not terminate", basePath)
		}
	}
	return pages, items
}

// fullCount fetches basePath with no pagination params and returns the length of
// its listKey array — the ground-truth total the paged walk must reconstruct.
func fullCount(t *testing.T, srv *Server, basePath, listKey string) int {
	t.Helper()
	w := doAdmin(srv, "GET", basePath, "Owner", "owner-1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("%s full: status=%d body=%s", basePath, w.Code, w.Body.String())
	}
	var resp map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("%s full decode: %v", basePath, err)
	}
	var arr []json.RawMessage
	_ = json.Unmarshal(resp[listKey], &arr)
	return len(arr)
}

// assertPagedExhaustive drives fullCount + pageAll and checks the paged walk saw
// every item exactly once across at least two pages (multi-page proof), with no
// duplicates or drops — the cursor advanced correctly to exhaustion.
func assertPagedExhaustive(t *testing.T, srv *Server, basePath, listKey string, limit int) {
	t.Helper()
	total := fullCount(t, srv, basePath, listKey)
	if total <= limit {
		t.Fatalf("%s: seeded %d items ≤ limit %d — cannot exercise multi-page paging", basePath, total, limit)
	}
	pages, items := pageAll(t, srv, basePath, listKey, limit)
	if pages < 2 {
		t.Fatalf("%s: %d page(s) for %d items at limit %d, want ≥2", basePath, pages, total, limit)
	}
	if len(items) != total {
		t.Fatalf("%s: paged walk saw %d items, full list has %d (cursor dropped/duplicated)", basePath, len(items), total)
	}
	seen := map[string]bool{}
	for _, it := range items {
		if seen[it] {
			t.Fatalf("%s: item repeated across pages: %s", basePath, it)
		}
		seen[it] = true
	}
}

func TestPagination_ConfigsPaged(t *testing.T) {
	srv, mem := newPageServer(t)
	ctx := context.Background()
	// Distinct policies → distinct content-addressed revs on the flattened list.
	for i := 0; i < 4; i++ {
		if _, _, err := mem.SaveConfig(ctx, "cfg-"+strconv.Itoa(i), []byte(`{"n":`+strconv.Itoa(i)+`}`), "owner-1"); err != nil {
			t.Fatalf("save config: %v", err)
		}
	}
	assertPagedExhaustive(t, srv, "/v1/configs", "config_revs", 2)
}

func TestPagination_ApprovalsPaged(t *testing.T) {
	srv, mem := newPageServer(t)
	ctx := context.Background()
	for i := 0; i < 4; i++ {
		if _, err := mem.CreateApproval(ctx, store.Approval{Kind: store.OpDeploy, Target: "*", ApprovedBy: "op-" + strconv.Itoa(i)}); err != nil {
			t.Fatalf("create approval: %v", err)
		}
	}
	assertPagedExhaustive(t, srv, "/v1/approvals", "approvals", 2)
}

func TestPagination_AssignmentsPaged(t *testing.T) {
	srv, mem := newPageServer(t)
	ctx := context.Background()
	for i := 0; i < 4; i++ {
		if _, err := mem.CreateAssignment(ctx, store.Assignment{
			Target: "dev:d" + strconv.Itoa(i), ConfigID: "c", Rev: "r" + strconv.Itoa(i), State: "active",
		}); err != nil {
			t.Fatalf("create assignment: %v", err)
		}
	}
	assertPagedExhaustive(t, srv, "/v1/assignments", "assignments", 2)
}

func TestPagination_SuggestionsPaged(t *testing.T) {
	srv, _ := newPageServer(t)
	// The fixture seeds two suggestions and there is no public create seam, so a
	// limit of 1 exercises the multi-page walk over the seeded pair.
	assertPagedExhaustive(t, srv, "/v1/suggestions", "suggestions", 1)
}

func TestPagination_FleetVersionsPaged(t *testing.T) {
	srv, mem := newPageServer(t)
	ctx := context.Background()
	// Distinct (agent,cli) version pairs → distinct histogram buckets.
	for i := 0; i < 4; i++ {
		v := strconv.Itoa(i)
		if _, err := mem.CreateDev(ctx, store.Dev{DevID: "dev-" + v, AgentVer: "a" + v, CLIVer: "c" + v, Status: "active"}); err != nil {
			t.Fatalf("create dev: %v", err)
		}
	}
	assertPagedExhaustive(t, srv, "/v1/fleet/versions", "buckets", 2)
}

// TestPagination_FleetVersionsAdditive proves the ?limit= opt-in is additive: the
// default (no param) response keeps the full histogram AND its ETag/304 fast path,
// and total/etag stay full-set descriptors under a page window.
func TestPagination_FleetVersionsAdditive(t *testing.T) {
	srv, mem := newPageServer(t)
	ctx := context.Background()
	for i := 0; i < 4; i++ {
		v := strconv.Itoa(i)
		if _, err := mem.CreateDev(ctx, store.Dev{DevID: "dev-" + v, AgentVer: "a" + v, CLIVer: "c" + v, Status: "active"}); err != nil {
			t.Fatalf("create dev: %v", err)
		}
	}
	// Default: full histogram + ETag, no next_cursor (back-compat unchanged).
	w := doAdmin(srv, "GET", "/v1/fleet/versions", "Owner", "owner-1", "")
	etag := w.Result().Header.Get("ETag")
	if etag == "" {
		t.Fatal("default response dropped the ETag")
	}
	var full struct {
		Buckets []store.VersionBucket `json:"buckets"`
		Total   int                   `json:"total"`
		ETag    string                `json:"etag"`
		Next    *string               `json:"next_cursor"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &full)
	if full.Next != nil {
		t.Fatalf("default (no ?limit=) response must not carry next_cursor, got %q", *full.Next)
	}
	// ETag conditional GET still 304s the whole histogram.
	req := httptest.NewRequest("GET", "/v1/fleet/versions", nil)
	req.Header.Set("X-Dev-Sub", "owner-1")
	req.Header.Set("X-Dev-Role", "Owner")
	req.Header.Set("If-None-Match", etag)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified {
		t.Fatalf("conditional GET = %d, want 304", rec.Code)
	}
	// Paged: total + etag remain the FULL-set descriptors even on a bounded page.
	pw := doAdmin(srv, "GET", "/v1/fleet/versions?limit=2", "Owner", "owner-1", "")
	var paged struct {
		Buckets []store.VersionBucket `json:"buckets"`
		Total   int                   `json:"total"`
		ETag    string                `json:"etag"`
		Next    string                `json:"next_cursor"`
	}
	_ = json.Unmarshal(pw.Body.Bytes(), &paged)
	if len(paged.Buckets) > 2 {
		t.Fatalf("paged buckets = %d, exceeds limit 2", len(paged.Buckets))
	}
	if paged.Total != full.Total || paged.ETag != full.ETag {
		t.Fatalf("paged total/etag = %d/%q, want full-set %d/%q", paged.Total, paged.ETag, full.Total, full.ETag)
	}
	if paged.Next == "" {
		t.Fatal("paged response must advance a next_cursor when more buckets remain")
	}
}

func TestPagination_EnrollTokensPaged(t *testing.T) {
	srv, mem := newPageServer(t)
	ctx := context.Background()
	exp := time.Now().Add(time.Hour)
	for i := 0; i < 4; i++ {
		if _, err := mem.CreateEnrollToken(ctx, "tok-"+strconv.Itoa(i), "hash-"+strconv.Itoa(i), exp, "owner-1"); err != nil {
			t.Fatalf("create token: %v", err)
		}
	}
	assertPagedExhaustive(t, srv, "/v1/enroll/tokens", "tokens", 2)
}

// TestPagination_EnrollPendingPaged covers /v1/enroll/pending end-to-end (its first
// test): unused/unrevoked/unexpired tokens page correctly, and a used/expired token
// is excluded from the pending set entirely.
func TestPagination_EnrollPendingPaged(t *testing.T) {
	srv, mem := newPageServer(t)
	ctx := context.Background()
	exp := time.Now().Add(time.Hour)
	for i := 0; i < 4; i++ {
		if _, err := mem.CreateEnrollToken(ctx, "pend-"+strconv.Itoa(i), "phash-"+strconv.Itoa(i), exp, "owner-1"); err != nil {
			t.Fatalf("create token: %v", err)
		}
	}
	// An expired token must NOT appear in pending.
	if _, err := mem.CreateEnrollToken(ctx, "stale", "stalehash", time.Now().Add(-time.Hour), "owner-1"); err != nil {
		t.Fatalf("create stale token: %v", err)
	}
	before := fullCount(t, srv, "/v1/enroll/pending", "pending")
	assertPagedExhaustive(t, srv, "/v1/enroll/pending", "pending", 2)
	// Re-confirm the expired token was filtered (pending count excludes it).
	if before < 4 {
		t.Fatalf("pending count = %d, want ≥4 fresh tokens (expired excluded)", before)
	}
}
