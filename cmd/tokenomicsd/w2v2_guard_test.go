package main

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// FRONTEND V2 scaffold guards (FRONTEND-V2-DESIGN.md §5-W0 / §6). These pin the
// serving contract, the per-route CSS + code split, the preview-pill honesty seam,
// the 11px type floor, and i18n-from-first-commit for the v2 app — WITHOUT touching
// the v1 app (its guards read web/src + spa/dist and are unaffected). The dist-
// backed assertions require `go generate ./cmd/tokenomicsd/` to have run.

func v2ServerFS(t *testing.T) fs.FS {
	t.Helper()
	sub, err := fs.Sub(spa2FS, "spa2")
	if err != nil {
		t.Fatalf("sub spa2 fs: %v", err)
	}
	return sub
}

// TestV2Serving proves /v2/ serves the app shell under the strict CSP, serves its
// content-hashed assets, and history-falls-back deep links to the shell — mounted
// under the /v2 prefix, with the v1 app at / untouched.
func TestV2Serving(t *testing.T) {
	h, err := spaHandler(v2ServerFS(t), "/v2")
	if err != nil {
		t.Fatalf("spa2 handler: %v", err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()

	// Shell at the mount root.
	resp, err := http.Get(ts.URL + "/v2/")
	if err != nil {
		t.Fatalf("GET /v2/: %v", err)
	}
	body, _ := readAllClose(resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v2/ = %d, want 200", resp.StatusCode)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); csp != spaCSP {
		t.Errorf("CSP = %q, want the strict spaCSP", csp)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing nosniff on the v2 shell")
	}
	// The shell references only the entry — never a lazy hub chunk (those load on
	// demand via the entry's import()s).
	if !strings.Contains(string(body), "/v2/dist/main.js") {
		t.Error("v2 shell does not reference /v2/dist/main.js")
	}
	for _, leak := range []string{"chunks/", "pulse-", "spend-"} {
		if strings.Contains(string(body), leak) {
			t.Errorf("v2 shell eagerly references %q — hub chunks must load on demand", leak)
		}
	}

	// The entry CSS is served; a deep link history-falls-back to the shell.
	for _, path := range []string{"/v2/dist/main.css", "/v2/dist/main.js"} {
		r, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, r.StatusCode)
		}
	}
	r, err := http.Get(ts.URL + "/v2/spend")
	if err != nil {
		t.Fatalf("GET /v2/spend: %v", err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Errorf("deep link /v2/spend = %d, want 200 (history fallback to shell)", r.StatusCode)
	}
}

// TestV2CodeAndCssSplit proves the reference split is real: the entry is one JS
// output, every hub is its own lazy JS chunk, and every hub ships a standalone CSS
// file off the first-paint path (loaded on navigation by ui/cssloader.ts).
func TestV2CodeAndCssSplit(t *testing.T) {
	sub := v2ServerFS(t)
	var jsOutputs, hubChunks []string
	err := fs.WalkDir(sub, "dist", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if strings.HasSuffix(p, ".js") {
			jsOutputs = append(jsOutputs, p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk dist: %v", err)
	}
	if len(jsOutputs) <= 1 {
		t.Fatalf("v2 produced %d JS outputs, want >1 (entry + hub chunks)", len(jsOutputs))
	}
	hubs := []string{"pulse", "spend", "levers", "rollouts", "fleet", "trust", "org"}
	for _, hub := range hubs {
		// A lazy hub JS chunk exists.
		matches, _ := fs.Glob(sub, "dist/chunks/"+hub+"-*.js")
		if len(matches) == 0 {
			t.Errorf("hub %q did not split into its own JS chunk", hub)
		} else {
			hubChunks = append(hubChunks, matches[0])
		}
		// A standalone per-hub CSS file exists (the CSS split).
		if _, err := fs.Stat(sub, "dist/"+hub+".css"); err != nil {
			t.Errorf("hub %q has no dist/%s.css chunk (per-route CSS split missing)", hub, hub)
		}
	}
	t.Logf("%d JS outputs; hub chunks: %v", len(jsOutputs), hubChunks)
}

// TestV2Honesty pins the preview-pill honesty seam (ADR-E1): the wired registry +
// PreviewPill exist, every hub view uses the shared stub or the pill, and the
// scaffold routes all user copy through t() (VAL-UI-007, no hardcoded UI strings).
func TestV2Honesty(t *testing.T) {
	wired := readRepoFile(t, "web2/src/wired.tsx")
	mustContain(t, "wired.tsx", wired, "export function PreviewPill")
	mustContain(t, "wired.tsx", wired, "export const wired")
	mustContain(t, "wired.tsx", wired, "isLive")

	// Every stub hub renders the shared honest empty state (which carries a pill);
	// Pulse carries the pill directly.
	for _, hub := range []string{"spend", "levers", "rollouts", "fleet", "trust", "org"} {
		src := readRepoFile(t, "web2/src/views/"+hub+".tsx")
		mustContain(t, hub+".tsx", src, "HubStub")
	}
	pulse := readRepoFile(t, "web2/src/views/pulse.tsx")
	mustContain(t, "pulse.tsx", pulse, "PreviewPill")
	mustContain(t, "pulse.tsx", pulse, "t(") // copy through the catalog

	// The shell + i18n scaffold routes copy through t() from the first commit.
	for _, f := range []string{"web2/src/shell.tsx", "web2/src/ui/empty.tsx", "web2/src/bar/spine.tsx"} {
		mustContain(t, f, readRepoFile(t, f), "t(")
	}
}

// TestV2TypeFloor proves the 11px type floor holds across all v2 CSS (VAL-UI: the
// v1 design-tokens guard only scans web/src/styles.css; this is the v2 twin).
func TestV2TypeFloor(t *testing.T) {
	root := repoPath(t, "web2/src")
	pxRe := regexp.MustCompile(`font-size\s*:\s*([0-9.]+)px`)
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".css") {
			return err
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		for _, m := range pxRe.FindAllStringSubmatch(string(b), -1) {
			px, _ := strconv.ParseFloat(m[1], 64)
			if px < 11 {
				t.Errorf("%s: font-size %spx is below the 11px floor", filepath.Base(path), m[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestV2I18nCheck runs web2/test/i18n_check.ts under node (VAL-UI-007) — the t()
// catalog swap + fallback proof for the v2 module. Skips if node is absent.
func TestV2I18nCheck(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not in PATH (required for the v2 i18n check): %v", err)
	}
	entry, err := filepath.Abs("../../web2/test/i18n_check.ts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(entry); err != nil {
		t.Fatalf("web2/test/i18n_check.ts missing: %v", err)
	}
	out := filepath.Join(t.TempDir(), "v2_i18n_check.mjs")
	res := esbuild.Build(esbuild.BuildOptions{
		EntryPoints: []string{entry},
		Outfile:     out,
		Bundle:      true,
		Write:       true,
		Format:      esbuild.FormatESModule,
		Platform:    esbuild.PlatformNode,
		Loader:      map[string]esbuild.Loader{".ts": esbuild.LoaderTS, ".tsx": esbuild.LoaderTSX},
	})
	if len(res.Errors) > 0 {
		t.Fatalf("esbuild v2 i18n check: %v", res.Errors)
	}
	b, err := exec.Command(node, out).CombinedOutput()
	if err != nil {
		t.Fatalf("v2 i18n check failed:\n%s\nerr: %v", b, err)
	}
	t.Logf("node: %s", b)
}
