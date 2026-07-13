//go:build ignore
// +build ignore

package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

func main() {
	// Build the SPA using esbuild (Go API — zero Node.js at build time).
	// Find repo root by looking for go.mod
	var repoRoot string
	for _, candidate := range []string{
		os.Getenv("TOKENOMICS_REPO_ROOT"),
		".",
		"..",
		"../..",
	} {
		if candidate == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(candidate, "go.mod")); err == nil {
			repoRoot = candidate
			break
		}
	}
	if repoRoot == "" {
		fmt.Fprintf(os.Stderr, "cannot find repo root (go.mod not found)\n")
		os.Exit(1)
	}

	distDir := filepath.Join(repoRoot, "cmd/tokenomicsd/spa/dist")
	absDistDir, err := filepath.Abs(distDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "abs dist: %v\n", err)
		os.Exit(1)
	}
	distDir = absDistDir

	// Clean the whole dist tree so exactly one main-*.js entry + a fresh set of
	// split chunks/ live in dist (a non-recursive file sweep would leak stale
	// chunks under dist/chunks/ across builds).
	if err := os.RemoveAll(distDir); err != nil {
		fmt.Fprintf(os.Stderr, "clean dist: %v\n", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "create dist: %v\n", err)
		os.Exit(1)
	}

	entryPoint := filepath.Join(repoRoot, "web/src/main.tsx")
	if _, err := os.Stat(entryPoint); err != nil {
		fmt.Fprintf(os.Stderr, "entry point not found: %s\n", entryPoint)
		os.Exit(1)
	}

	// Vendored runtime deps (web/vendor/): preact + signals module builds are
	// committed to the repo and BUNDLED into the output, so the served app is
	// fully self-contained — no CDN/import-map, which is what lets the spine
	// enforce a strict `script-src 'self'` CSP (VAL-SPA-017).
	vendorAbs := func(rel string) string {
		p, err := filepath.Abs(filepath.Join(repoRoot, rel))
		if err != nil {
			fmt.Fprintf(os.Stderr, "abs vendor %s: %v\n", rel, err)
			os.Exit(1)
		}
		if _, err := os.Stat(p); err != nil {
			fmt.Fprintf(os.Stderr, "vendored dep missing: %s\n", p)
			os.Exit(1)
		}
		return p
	}
	aliases := map[string]string{
		"preact":               vendorAbs("web/vendor/preact/preact.module.js"),
		"preact/hooks":         vendorAbs("web/vendor/preact-hooks/hooks.module.js"),
		"preact/jsx-runtime":   vendorAbs("web/vendor/preact-jsx-runtime/jsxRuntime.module.js"),
		"@preact/signals":      vendorAbs("web/vendor/signals/signals.module.js"),
		"@preact/signals-core": vendorAbs("web/vendor/signals-core/signals-core.module.js"),
	}

	fmt.Fprintf(os.Stderr, "Building SPA:\n  repo: %s\n  entry: %s\n  dist: %s\n", repoRoot, entryPoint, distDir)

	result := api.Build(api.BuildOptions{
		EntryPoints:       []string{entryPoint},
		Outdir:            distDir,
		Bundle:            true,
		Write:             true,
		Metafile:          true,
		MinifyWhitespace:  true,
		MinifyIdentifiers: true,
		MinifySyntax:      true,
		Sourcemap:         api.SourceMapExternal,
		Format:            api.FormatESModule,
		// Route-split lazy views (web/src/lazyviews.tsx): every dynamic import()
		// becomes its own output chunk, so the config editor / deploy / per-dev
		// detail / audit / skill-viewer leave the initial fleet-route bundle and
		// load on first navigation (VAL-SPA-004). Splitting requires Format=esm.
		Splitting: true,
		Loader: map[string]api.Loader{
			".tsx": api.LoaderTSX,
			".ts":  api.LoaderTS,
		},
		JSX:             api.JSXAutomatic,
		JSXImportSource: "preact",
		Alias:           aliases,
		// Content-hashing for immutable caching. Split chunks land under
		// dist/chunks/ so the top level of dist holds ONLY the main-* entry assets
		// (updateIndexHTML + the bundle-budget gate key off that).
		EntryNames: "[name]-[hash]",
		ChunkNames: "chunks/[name]-[hash]",
		LogLevel:   api.LogLevelInfo,
	})

	fmt.Fprintf(os.Stderr, "Build complete: %d errors, %d warnings\n", len(result.Errors), len(result.Warnings))
	for _, e := range result.Errors {
		fmt.Fprintf(os.Stderr, "  error: %v\n", e)
	}
	for _, w := range result.Warnings {
		fmt.Fprintf(os.Stderr, "  warning: %v\n", w)
	}
	if len(result.Errors) > 0 {
		os.Exit(1)
	}

	// Per-lazy-view CSS sheets (board #6 / VAL-SPA-002). The views are already
	// dynamic-import chunks, but their CSS used to ride the whole-file styles.css
	// that main.tsx imports unconditionally — so it weighed on the first paint of a
	// route that never shows them. Each view's rules now live in web/src/views/
	// <view>.css, built HERE as standalone CSS entries that NO JS imports: they stay
	// out of the entry's static-import graph, so writeInitialManifest correctly keeps
	// them off the budget gate's critical path. web/src/viewcss.ts injects the sheet
	// on first navigation to the view. Names are unhashed so the loader can build the
	// URL without a manifest lookup (the sheets are same-origin and revalidate).
	viewCSS := []string{
		"simulator", "configs", "deploy", "audit", "detail", "skills",
		// board #15 route-split these too, so their CSS leaves first paint as well.
		"fleet", "usage", "enroll", "suggestions", "rollout", "approvals",
	}
	cssEntries := make([]api.EntryPoint, 0, len(viewCSS))
	for _, v := range viewCSS {
		in := filepath.Join(repoRoot, "web/src/views", v+".css")
		if _, err := os.Stat(in); err != nil {
			fmt.Fprintf(os.Stderr, "view sheet missing: %s\n", in)
			os.Exit(1)
		}
		cssEntries = append(cssEntries, api.EntryPoint{InputPath: in, OutputPath: v})
	}
	cssResult := api.Build(api.BuildOptions{
		EntryPointsAdvanced: cssEntries,
		Outdir:              distDir,
		Bundle:              true,
		Write:               true,
		MinifyWhitespace:    true,
		MinifySyntax:        true,
		Sourcemap:           api.SourceMapExternal,
		EntryNames:          "[name]",
		LogLevel:            api.LogLevelInfo,
	})
	fmt.Fprintf(os.Stderr, "SPA view CSS: %d errors, %d warnings\n", len(cssResult.Errors), len(cssResult.Warnings))
	for _, e := range cssResult.Errors {
		fmt.Fprintf(os.Stderr, "  error: %v\n", e)
	}
	if len(cssResult.Errors) > 0 {
		os.Exit(1)
	}

	if entries, err := os.ReadDir(distDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() && filepath.Ext(e.Name()) == ".js" {
				info, _ := e.Info()
				fmt.Printf("SPA bundle: %s (%d bytes)\n", e.Name(), info.Size())
			}
		}
	}

	// Write the initial critical-path manifest so the bundle-budget gate
	// (VAL-SPA-002/003) measures the REAL first-load payload — the entry plus the
	// shared chunks it STATICALLY imports (the preact/signals runtime + landing
	// view) — and NOT the lazy view chunks (configs/deploy/detail/skills/audit),
	// which are fetched only on navigation. Derived from esbuild's metafile so it
	// stays correct as the chunk graph changes.
	// Persist esbuild's metafile next to the bundle. It is the ONLY honest source for
	// "what is actually on first paint and why" (which module pulled which chunk in),
	// so the bundle-diet work reads it instead of guessing from file names. dist/ is
	// generated + gitignored, so this costs the repo nothing.
	if err := os.WriteFile(filepath.Join(distDir, "metafile.json"), []byte(result.Metafile), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write metafile: %v\n", err)
		os.Exit(1)
	}

	if err := writeInitialManifest(distDir, result.Metafile); err != nil {
		fmt.Fprintf(os.Stderr, "write initial manifest: %v\n", err)
		os.Exit(1)
	}

	// Update the index.html to reference the built bundle
	indexPath := filepath.Join(repoRoot, "cmd/tokenomicsd/spa/index.html")
	if err := updateIndexHTML(indexPath, distDir); err != nil {
		fmt.Fprintf(os.Stderr, "update index.html: %v\n", err)
		os.Exit(1)
	}

	fmt.Fprintf(os.Stderr, "SPA build complete\n")
}

// writeInitialManifest parses esbuild's metafile and writes
// dist/initial-manifest.json: the sorted basenames (relative to dist) of the
// entry bundle, the entry CSS, and every chunk reachable from the entry via a
// STATIC import (kind "import-statement") — i.e. the true first-load payload.
// Lazy view chunks, reached only via "dynamic-import", are excluded.
func writeInitialManifest(distDir, metafileJSON string) error {
	var mf struct {
		Outputs map[string]struct {
			Imports []struct {
				Path string `json:"path"`
				Kind string `json:"kind"`
			} `json:"imports"`
			EntryPoint string `json:"entryPoint"`
			CSSBundle  string `json:"cssBundle"`
		} `json:"outputs"`
	}
	if err := json.Unmarshal([]byte(metafileJSON), &mf); err != nil {
		return fmt.Errorf("parse metafile: %w", err)
	}

	// Index outputs by their path RELATIVE TO dist (metafile keys are cwd-relative
	// or absolute; we normalize on the last "dist/" segment so "chunks/…" is kept).
	type edge struct{ rel, kind string }
	type node struct {
		imports []edge
		css     string
	}
	byRel := map[string]node{}
	var entryRel string
	for outPath, o := range mf.Outputs {
		rel := distRel(outPath)
		imps := make([]edge, 0, len(o.Imports))
		for _, im := range o.Imports {
			imps = append(imps, edge{distRel(im.Path), im.Kind})
		}
		byRel[rel] = node{imports: imps, css: distRel(o.CSSBundle)}
		if o.EntryPoint != "" && strings.HasPrefix(rel, "main-") && strings.HasSuffix(rel, ".js") {
			entryRel = rel
		}
	}
	if entryRel == "" {
		return fmt.Errorf("metafile: no main-*.js entry output found")
	}

	// BFS the entry's STATIC import graph.
	initial := map[string]bool{}
	queue := []string{entryRel}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if initial[cur] {
			continue
		}
		initial[cur] = true
		for _, im := range byRel[cur].imports {
			if im.kind == "import-statement" && !initial[im.rel] {
				queue = append(queue, im.rel)
			}
		}
	}
	// The entry CSS is always on the critical path (linked in <head>).
	if css := byRel[entryRel].css; css != "" && css != "." {
		initial[css] = true
	}

	files := make([]string, 0, len(initial))
	for f := range initial {
		files = append(files, f)
	}
	sort.Strings(files)

	out, err := json.MarshalIndent(struct {
		Entry string   `json:"entry"`
		Files []string `json:"files"`
	}{Entry: entryRel, Files: files}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(distDir, "initial-manifest.json"), append(out, '\n'), 0o644)
}

// distRel normalizes a metafile path to its location relative to the dist dir,
// keeping any "chunks/" subdir. Metafile paths may be cwd-relative or absolute;
// we key on the last "dist/" segment.
func distRel(p string) string {
	if p == "" {
		return ""
	}
	p = filepath.ToSlash(p)
	if i := strings.LastIndex(p, "/dist/"); i >= 0 {
		return p[i+len("/dist/"):]
	}
	if strings.HasPrefix(p, "dist/") {
		return p[len("dist/"):]
	}
	return filepath.Base(p)
}

func updateIndexHTML(indexPath string, distDir string) error {
	// Find the built bundle file
	var bundleFile, cssFile string

	entries, err := os.ReadDir(distDir)
	if err != nil {
		return err
	}

	// Match the ENTRY assets by name, not by "first file with this extension": dist
	// also holds the per-lazy-view sheets (audit.css, configs.css, …), and audit.css
	// sorts before main-*.css — picking the first .css linked the audit sheet as the
	// app stylesheet and shipped the SPA with no styling at all.
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "main-") {
			continue
		}
		if filepath.Ext(name) == ".js" && bundleFile == "" {
			bundleFile = name
		} else if filepath.Ext(name) == ".css" && cssFile == "" {
			cssFile = name
		}
	}

	if bundleFile == "" {
		return fmt.Errorf("no .js bundle found in %s", distDir)
	}

	// Read the bundle to compute its SHA256 for SRI
	bundlePath := filepath.Join(distDir, bundleFile)
	bundleContent, err := os.ReadFile(bundlePath)
	if err != nil {
		return err
	}
	sri := "sha256-" + base64SRI(bundleContent)

	// Generate index.html referencing only same-origin assets: the bundle is
	// self-contained (vendored preact), so the page runs clean under the strict
	// `script-src 'self'` CSP the server sends (VAL-SPA-017). No import map, no
	// inline script, no CDN.
	html := fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>Tokenomics Admin</title>
  <meta name="color-scheme" content="light dark" />
%s  <script type="module" src="/dist/%s" integrity="%s"></script>
</head>
<body>
  <main id="app"></main>
</body>
</html>
`, cssRef(cssFile), bundleFile, sri)

	return os.WriteFile(indexPath, []byte(html), 0o644)
}

func cssRef(cssFile string) string {
	if cssFile == "" {
		return ""
	}
	return fmt.Sprintf("  <link rel=\"stylesheet\" href=\"/dist/%s\" />\n", cssFile)
}

func base64SRI(data []byte) string {
	hash := sha256.Sum256(data)
	return base64.StdEncoding.EncodeToString(hash[:])
}
