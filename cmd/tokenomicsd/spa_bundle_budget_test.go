package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"regexp"
	"strings"
	"testing"

	"tokenomics/internal/core/testutil/perfbudget"
)

// bundleGzCapBytes is the HARD initial-route bundle budget: the gzipped entry
// bundle (main-*.js + main-*.css, NOT the lazy chunks/*) must stay at or under
// this. It is sourced from bench-budgets.json's `spa_first_paint` row so the
// number lives in one place (VAL-SPA-002 / VAL-SPA-003).
func bundleGzCapBytes(t *testing.T) int64 {
	t.Helper()
	reg, err := perfbudget.Load("../../bench-budgets.json")
	if err != nil {
		t.Fatalf("load bench-budgets: %v", err)
	}
	b, ok := reg.Get("spa_first_paint")
	if !ok {
		t.Fatal("bench-budgets.json missing spa_first_paint budget")
	}
	if b.Kind != perfbudget.RSSCap || b.Bytes <= 0 {
		t.Fatalf("spa_first_paint must be an RSSCap byte budget, got kind=%v bytes=%d", b.Kind, b.Bytes)
	}
	return b.Bytes
}

// entryBundleGz gzips every asset on the INITIAL critical path — the entry
// bundle, its CSS, and the shared chunks it statically imports (the preact/signals
// runtime + landing view) — and returns the summed compressed size + per-file
// breakdown. The set is read from dist/initial-manifest.json, which web.go derives
// from esbuild's metafile, so lazy view chunks (configs/deploy/detail/skills/audit,
// reached only via dynamic import(), VAL-SPA-004) are correctly EXCLUDED — they do
// not load on first paint.
func entryBundleGz(t *testing.T) (total int64, breakdown map[string]int64) {
	t.Helper()
	raw, err := fs.ReadFile(spaFS, "spa/dist/initial-manifest.json")
	if err != nil {
		t.Fatalf("read embedded initial-manifest.json (did `go generate ./cmd/tokenomicsd/` run?): %v", err)
	}
	var manifest struct {
		Entry string   `json:"entry"`
		Files []string `json:"files"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("parse initial-manifest.json: %v", err)
	}
	if len(manifest.Files) == 0 {
		t.Fatal("initial-manifest.json lists no files")
	}
	breakdown = map[string]int64{}
	for _, rel := range manifest.Files {
		data, err := fs.ReadFile(spaFS, path.Join("spa/dist", rel))
		if err != nil {
			t.Fatalf("read initial asset %s: %v", rel, err)
		}
		gz := int64(len(gzipBytes(data)))
		breakdown[rel] = gz
		total += gz
	}
	return total, breakdown
}

func gzipBytes(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, _ = w.Write(b)
	_ = w.Close()
	return buf.Bytes()
}

// TestSPABundleGzBudget is the VAL-SPA-002 CI gate: it gzip-measures the embedded
// entry bundle and FAILS when the total exceeds the 50KB hard cap. It also reports
// the measured KB and the delta to the 24–32KB aim band (the tighter target the
// contract names) without failing on the aim band — only the 50KB cap is hard.
func TestSPABundleGzBudget(t *testing.T) {
	cap := bundleGzCapBytes(t)
	total, breakdown := entryBundleGz(t)

	for name, gz := range breakdown {
		t.Logf("  %-24s %6.1f KB gz", name, float64(gz)/1024)
	}
	t.Logf("entry bundle total: %.1f KB gz (hard cap %.1f KB)", float64(total)/1024, float64(cap)/1024)

	// Aim-band telemetry (VAL-SPA-002 asks for a 24–32KB aim delta), informational.
	const aimLoKB, aimHiKB = 24.0, 32.0
	totalKB := float64(total) / 1024
	switch {
	case totalKB > aimHiKB:
		t.Logf("aim-band: %.1f KB is %.1f KB ABOVE the %.0f KB aim ceiling (under the hard cap, but trim toward %.0f–%.0f KB)", totalKB, totalKB-aimHiKB, aimHiKB, aimLoKB, aimHiKB)
	case totalKB < aimLoKB:
		t.Logf("aim-band: %.1f KB is under the %.0f KB aim floor — excellent", totalKB, aimLoKB)
	default:
		t.Logf("aim-band: %.1f KB is within the %.0f–%.0f KB aim band", totalKB, aimLoKB, aimHiKB)
	}

	if err := checkGzCap(total, cap); err != nil {
		t.Errorf("VAL-SPA-002 bundle budget: %v", err)
	}
}

// checkGzCap is the pure, HARD (no-tolerance) budget assertion — its own function
// so TestSPABundleGzBudget_EnforcesCap can prove it has teeth without perturbing
// the real embedded bundle.
func checkGzCap(total, cap int64) error {
	if total > cap {
		return &capError{total: total, cap: cap}
	}
	return nil
}

type capError struct{ total, cap int64 }

func (e *capError) Error() string {
	return fmt.Sprintf("gzipped entry bundle %.1f KB exceeds hard cap %.1f KB (over by %.1f KB / %d bytes)",
		float64(e.total)/1024, float64(e.cap)/1024, float64(e.total-e.cap)/1024, e.total-e.cap)
}

// TestSPABundleGzBudget_EnforcesCap proves the gate has TEETH: an over-cap total
// must be rejected, and an at/under-cap total accepted. This is the permanent
// RED/GREEN proof (the live over-cap-fixture demonstration is in the worker report).
func TestSPABundleGzBudget_EnforcesCap(t *testing.T) {
	cap := bundleGzCapBytes(t)
	if err := checkGzCap(cap+1, cap); err == nil {
		t.Error("checkGzCap accepted an OVER-cap bundle — the gate has no teeth")
	}
	if err := checkGzCap(cap, cap); err != nil {
		t.Errorf("checkGzCap rejected an exactly-at-cap bundle: %v", err)
	}
	if err := checkGzCap(cap-1, cap); err != nil {
		t.Errorf("checkGzCap rejected an under-cap bundle: %v", err)
	}
}

// TestSPAWarmCacheRevalidates is the VAL-SPA-003 warm-cache proxy: the shell
// (index.html) carries an ETag, and a warm client that sends If-None-Match gets a
// bodiless 304; the content-hashed /dist/* bundle is served immutable (cache
// forever), which is the achievable stand-in for a browser first-paint number.
func TestSPAWarmCacheRevalidates(t *testing.T) {
	sub, err := fs.Sub(spaFS, "spa")
	if err != nil {
		t.Fatalf("sub spa fs: %v", err)
	}
	h, err := spaHandler(sub, "")
	if err != nil {
		t.Fatalf("spaHandler: %v", err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()

	// Cold shell fetch → 200 + an ETag.
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cold GET / = %d, want 200", resp.StatusCode)
	}
	etag := resp.Header.Get("ETag")
	if etag == "" {
		t.Fatal("shell response has no ETag — warm-cache revalidation impossible")
	}

	// Warm revalidation: If-None-Match → 304, empty body.
	req, _ := http.NewRequest("GET", ts.URL+"/", nil)
	req.Header.Set("If-None-Match", etag)
	resp2, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("warm GET /: %v", err)
	}
	body, _ := readAllClose(resp2)
	if resp2.StatusCode != http.StatusNotModified {
		t.Fatalf("warm GET / = %d, want 304 Not Modified", resp2.StatusCode)
	}
	if len(body) != 0 {
		t.Errorf("304 response carried a %d-byte body, want empty", len(body))
	}

	// The content-hashed bundle is immutable (warm cache never re-fetches it).
	var bundle string
	entries, _ := fs.ReadDir(spaFS, "spa/dist")
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "main-") && strings.HasSuffix(e.Name(), ".js") {
			bundle = "/dist/" + e.Name()
			break
		}
	}
	if bundle == "" {
		t.Fatal("no /dist/main-*.js bundle embedded")
	}
	resp3, err := http.Get(ts.URL + bundle)
	if err != nil {
		t.Fatalf("GET %s: %v", bundle, err)
	}
	resp3.Body.Close()
	if cc := resp3.Header.Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("bundle Cache-Control = %q, want immutable (warm cache must not re-fetch)", cc)
	}
}

func readAllClose(resp *http.Response) ([]byte, error) {
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, err := buf.ReadFrom(resp.Body)
	return buf.Bytes(), err
}

// TestSPAViewCssSplit pins board #6's durable fix: every lazy view's CSS is its own
// standalone sheet that is BUILT, SERVED, and — the whole point — kept OFF the
// initial critical path. Regressing any view's rules back into the whole-file
// styles.css would silently re-inflate first paint and eat the lowered gz cap, so
// each half is asserted: the sheet exists in dist, it is NOT in the initial
// manifest, and the loader that injects it on navigation is wired into lazyviews.
func TestSPAViewCssSplit(t *testing.T) {
	views := []string{
		"simulator", "configs", "deploy", "audit", "detail", "skills",
		"fleet", "usage", "enroll", "suggestions", "rollout", "approvals",
	}

	// Each view sheet is a real built artifact.
	for _, v := range views {
		if _, err := fs.Stat(spaFS, "spa/dist/"+v+".css"); err != nil {
			t.Errorf("lazy view %q has no dist/%s.css sheet (web.go must build it as a standalone CSS entry): %v", v, v, err)
		}
	}

	// ...and NONE of them rides the first paint. This is the assertion the budget
	// depends on: the manifest is what TestSPABundleGzBudget gzips.
	raw, err := fs.ReadFile(spaFS, "spa/dist/initial-manifest.json")
	if err != nil {
		t.Fatalf("read initial-manifest.json (did `go generate ./cmd/tokenomicsd/` run?): %v", err)
	}
	var manifest struct {
		Files []string `json:"files"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("parse initial-manifest.json: %v", err)
	}
	for _, f := range manifest.Files {
		for _, v := range views {
			if f == v+".css" {
				t.Errorf("view sheet %s.css is on the INITIAL critical path — it must load on navigation only (lazyviews.tsx → viewcss.ts), never on first paint", v)
			}
		}
	}

	// The loader seam is wired: each split boundary names the sheet that carries it.
	lazy := readRepoFile(t, "web/src/lazyviews.tsx")
	mustContain(t, "lazyviews.tsx", lazy, "loadViewCss")
	for _, v := range views {
		mustContain(t, "lazyviews.tsx", lazy, "'"+v+"'")
	}
	mustContain(t, "viewcss.ts", readRepoFile(t, "web/src/viewcss.ts"), "export function loadViewCss")
}

// TestSPAOnlyLandingRouteIsEager pins board #15's invariant: HomeView ("/") is the
// ONLY route view the router may import statically. Every other view must come from
// lazyviews.tsx, or it lands back in the eager chunk and re-inflates first paint —
// which is exactly what happened before: eight views shared one 13.9 KB gz chunk of
// which a first paint executes exactly one. Adding a `import { XView } from
// './views/x.jsx'` to router.tsx is the regression this catches.
func TestSPAOnlyLandingRouteIsEager(t *testing.T) {
	router := readRepoFile(t, "web/src/router.tsx")
	staticViewImport := regexp.MustCompile(`(?m)^import\s+\{\s*(\w+)\s*\}\s+from\s+'\./views/`)
	for _, m := range staticViewImport.FindAllStringSubmatch(router, -1) {
		if m[1] != "HomeView" {
			t.Errorf("router.tsx statically imports %s from ./views/ — only HomeView (the landing route) may be eager; route it through lazyviews.tsx", m[1])
		}
	}

	// The lazy harness actually carries them.
	lazy := readRepoFile(t, "web/src/lazyviews.tsx")
	for _, v := range []string{
		"FleetView", "UsageView", "EnrollView", "SuggestionsView", "RolloutView",
		"ApprovalsView", "TeamsView", "SimulatorView", "ConfigsView", "DeployView",
		"AuditView", "DevDetailView", "DevSkillsView", "SkillView",
	} {
		mustContain(t, "lazyviews.tsx", lazy, "export const "+v+" = lazyView")
	}
}
