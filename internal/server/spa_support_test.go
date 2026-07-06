package server_test

// Tests for the SPA cross-cutting server surface: the paged fleet feed
// (VAL-SPA-018/025 refetch target, VAL-FLEET-001 substrate), audit cursor
// paging (VAL-SPA-028), and cache-forever-by-hash skill content headers.

import (
	"context"
	"fmt"
	"net/http"
	"testing"
)

type fleetListBody struct {
	Devs []struct {
		DevID    string `json:"dev_id"`
		Name     string `json:"name"`
		Status   string `json:"status"`
		Hostname string `json:"hostname"`
	} `json:"devs"`
	Next        string `json:"next"`
	ETag        string `json:"etag"`
	GeneratedAt string `json:"generated_at"`
}

func TestFleetList_PagedETagConsentAndAuditorCarveOut(t *testing.T) {
	h := newHarness(t)

	// Anonymous → 401.
	if resp := h.req(t, "GET", "/v1/fleet", "", "", nil); resp.StatusCode != 401 {
		t.Fatalf("anon fleet = %d, want 401", resp.StatusCode)
	}

	// Full first page as admin: all five seeded devs, dev_id-sorted.
	resp := h.req(t, "GET", "/v1/fleet", "Admin", "root@corp", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("fleet = %d, want 200", resp.StatusCode)
	}
	etag := resp.Header.Get("ETag")
	var page fleetListBody
	decodeBody(t, resp, &page)
	if len(page.Devs) != 5 || page.Next != "" {
		t.Fatalf("fleet page = %d devs next=%q, want 5 devs no next", len(page.Devs), page.Next)
	}
	for i := 1; i < len(page.Devs); i++ {
		if page.Devs[i-1].DevID >= page.Devs[i].DevID {
			t.Fatalf("devs not dev_id-sorted: %q >= %q", page.Devs[i-1].DevID, page.Devs[i].DevID)
		}
	}
	if etag == "" || page.ETag != etag {
		t.Fatalf("etag header %q vs body %q must match and be non-empty", etag, page.ETag)
	}

	// hostname is inventory-consent-gated: alice granted inventory (visible),
	// dave granted nothing (redacted).
	byID := map[string]string{}
	for _, d := range page.Devs {
		byID[d.DevID] = d.Hostname
	}
	if byID["dev-alice"] == "" {
		t.Fatalf("dev-alice hostname missing despite inventory consent")
	}
	if byID["dev-dave"] != "" {
		t.Fatalf("dev-dave hostname %q leaked without inventory consent", byID["dev-dave"])
	}

	// Warm load: If-None-Match → 304 with no body (VAL-FLEET-002 substrate).
	r2, _ := http.NewRequest("GET", h.ts.URL+"/v1/fleet", nil)
	r2.Header.Set("X-Dev-Role", "Admin")
	r2.Header.Set("X-Dev-Sub", "root@corp")
	r2.Header.Set("If-None-Match", etag)
	resp2, err := h.ts.Client().Do(r2)
	if err != nil {
		t.Fatalf("warm fleet: %v", err)
	}
	if resp2.StatusCode != 304 {
		t.Fatalf("warm fleet = %d, want 304", resp2.StatusCode)
	}
	resp2.Body.Close()

	// Cursor paging: limit=2 pages walk the whole set without overlap.
	seen := map[string]bool{}
	cursor := ""
	for pages := 0; pages < 4; pages++ {
		url := "/v1/fleet?limit=2"
		if cursor != "" {
			url += "&cursor=" + cursor
		}
		resp := h.req(t, "GET", url, "Admin", "root@corp", nil)
		if resp.StatusCode != 200 {
			t.Fatalf("fleet page %d = %d, want 200", pages, resp.StatusCode)
		}
		var p fleetListBody
		decodeBody(t, resp, &p)
		for _, d := range p.Devs {
			if seen[d.DevID] {
				t.Fatalf("dev %s returned twice across pages", d.DevID)
			}
			seen[d.DevID] = true
		}
		if p.Next == "" {
			break
		}
		cursor = p.Next
	}
	if len(seen) != 5 {
		t.Fatalf("cursor walk covered %d devs, want 5", len(seen))
	}

	// Auditor PII carve-out: hostname stripped even where consented.
	resp3 := h.req(t, "GET", "/v1/fleet", "Auditor", "aud@corp", nil)
	if resp3.StatusCode != 200 {
		t.Fatalf("auditor fleet = %d, want 200", resp3.StatusCode)
	}
	var audPage fleetListBody
	decodeBody(t, resp3, &audPage)
	for _, d := range audPage.Devs {
		if d.Hostname != "" {
			t.Fatalf("auditor sees hostname %q for %s — carve-out broken", d.Hostname, d.DevID)
		}
	}
}

func TestAudit_CursorPagedNewestFirst(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	for i := 1; i <= 7; i++ {
		if _, err := h.fx.Store.AppendAudit(ctx, "root@corp", "admin",
			fmt.Sprintf("action-%d", i), fmt.Sprintf("target-%d", i), nil); err != nil {
			t.Fatalf("seed audit %d: %v", i, err)
		}
	}

	type pageBody struct {
		Audit []struct {
			Seq    int64  `json:"seq"`
			Actor  string `json:"actor"`
			Action string `json:"action"`
			Target string `json:"target"`
			At     string `json:"at"`
		} `json:"audit"`
		Count      int   `json:"count"`
		NextCursor int64 `json:"next_cursor"`
	}

	// Page 1: newest first (7,6,5), advance cursor.
	resp := h.req(t, "GET", "/v1/audit?limit=3", "Auditor", "aud@corp", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("audit page = %d, want 200", resp.StatusCode)
	}
	var p1 pageBody
	decodeBody(t, resp, &p1)
	if len(p1.Audit) != 3 || p1.Audit[0].Seq != 7 || p1.Audit[2].Seq != 5 {
		t.Fatalf("page1 = %+v, want seqs 7,6,5", p1.Audit)
	}
	if p1.Count != 7 || p1.NextCursor != 5 {
		t.Fatalf("page1 count=%d next=%d, want 7/5", p1.Count, p1.NextCursor)
	}
	// Every row carries the who/when/what the audit view renders (SPA-028).
	for _, e := range p1.Audit {
		if e.Actor == "" || e.Action == "" || e.Target == "" || e.At == "" {
			t.Fatalf("audit row missing actor/action/target/at: %+v", e)
		}
	}

	// Page 2 via cursor.
	resp = h.req(t, "GET", fmt.Sprintf("/v1/audit?limit=3&cursor=%d", p1.NextCursor), "Auditor", "aud@corp", nil)
	var p2 pageBody
	decodeBody(t, resp, &p2)
	if len(p2.Audit) != 3 || p2.Audit[0].Seq != 4 || p2.Audit[2].Seq != 2 {
		t.Fatalf("page2 seqs = %+v, want 4,3,2", p2.Audit)
	}

	// Final page exhausts (next_cursor = 0).
	resp = h.req(t, "GET", fmt.Sprintf("/v1/audit?limit=3&cursor=%d", p2.NextCursor), "Auditor", "aud@corp", nil)
	var p3 pageBody
	decodeBody(t, resp, &p3)
	if len(p3.Audit) != 1 || p3.Audit[0].Seq != 1 || p3.NextCursor != 0 {
		t.Fatalf("page3 = %+v next=%d, want seq 1 and next 0", p3.Audit, p3.NextCursor)
	}

	// No-param shape unchanged: full chain, ascending (back-compat).
	resp = h.req(t, "GET", "/v1/audit", "Auditor", "aud@corp", nil)
	var full pageBody
	decodeBody(t, resp, &full)
	if len(full.Audit) != 7 || full.Audit[0].Seq != 1 {
		t.Fatalf("no-param audit = %d rows first seq %v, want 7 ascending", len(full.Audit), full.Audit)
	}

	// Defense-in-depth: viewer lacks read_audit → 403 server-side.
	if resp := h.req(t, "GET", "/v1/audit?limit=3", "Viewer", "v@corp", nil); resp.StatusCode != 403 {
		t.Fatalf("viewer audit = %d, want 403", resp.StatusCode)
	}
}

func TestSkillContent_CacheForeverByHash(t *testing.T) {
	h := newHarness(t)

	// Resolve the seeded consented blob (dev-alice roster).
	resp := h.req(t, "GET", "/v1/devs/dev-alice/skills", "Admin", "root@corp", nil)
	var roster struct {
		Skills []struct {
			Name   string `json:"name"`
			SHA256 string `json:"sha256"`
		} `json:"skills"`
	}
	decodeBody(t, resp, &roster)
	if len(roster.Skills) == 0 {
		t.Fatalf("no seeded skills for dev-alice")
	}
	sha := roster.Skills[0].SHA256

	resp = h.req(t, "GET", "/v1/skills/"+sha, "Admin", "root@corp", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("skill content = %d, want 200", resp.StatusCode)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "private, max-age=31536000, immutable" {
		t.Fatalf("Cache-Control = %q, want cache-forever-by-hash immutable", cc)
	}
	wantETag := `"` + sha + `"`
	if et := resp.Header.Get("ETag"); et != wantETag {
		t.Fatalf("ETag = %q, want %q", et, wantETag)
	}
	if body := readAll(t, resp); len(body) == 0 {
		t.Fatalf("empty skill body")
	}

	// Conditional re-open: If-None-Match → 304 (zero content transfer).
	r, _ := http.NewRequest("GET", h.ts.URL+"/v1/skills/"+sha, nil)
	r.Header.Set("X-Dev-Role", "Admin")
	r.Header.Set("X-Dev-Sub", "root@corp")
	r.Header.Set("If-None-Match", wantETag)
	resp2, err := h.ts.Client().Do(r)
	if err != nil {
		t.Fatalf("conditional get: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != 304 {
		t.Fatalf("conditional skill get = %d, want 304", resp2.StatusCode)
	}
}
