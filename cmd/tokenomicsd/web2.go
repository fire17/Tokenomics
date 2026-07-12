//go:build ignore
// +build ignore

package main

// FRONTEND V2 esbuild driver (FRONTEND-V2-DESIGN.md §5-W0). Builds the web2/ app
// into cmd/tokenomicsd/spa2/dist, served at /v2/. Independent of the v1 SPA build
// (web.go → spa/dist) — the old app is untouched.
//
// Per-route CSS split: main.tsx is the JS entry (shell + tokens = first paint);
// each hub's CSS is a SEPARATE entry point emitted as dist/<hub>.css and injected
// on navigation by web2/src/ui/cssloader.ts. Route CSS is never imported by any
// TS module, so nothing bundles it into the entry — that is what keeps a hub's CSS
// off every other hub's first paint (no esbuild built-in CSS-split duplication).

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/evanw/esbuild/pkg/api"
)

func main() {
	var repoRoot string
	for _, candidate := range []string{os.Getenv("TOKENOMICS_REPO_ROOT"), ".", "..", "../.."} {
		if candidate == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(candidate, "go.mod")); err == nil {
			repoRoot = candidate
			break
		}
	}
	if repoRoot == "" {
		fmt.Fprintln(os.Stderr, "cannot find repo root (go.mod not found)")
		os.Exit(1)
	}

	distDir, err := filepath.Abs(filepath.Join(repoRoot, "cmd/tokenomicsd/spa2/dist"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "abs dist: %v\n", err)
		os.Exit(1)
	}
	if err := os.RemoveAll(distDir); err != nil {
		fmt.Fprintf(os.Stderr, "clean dist: %v\n", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "create dist: %v\n", err)
		os.Exit(1)
	}

	src := filepath.Join(repoRoot, "web2/src")
	entryMain := filepath.Join(src, "main.tsx")
	if _, err := os.Stat(entryMain); err != nil {
		fmt.Fprintf(os.Stderr, "entry point not found: %s\n", entryMain)
		os.Exit(1)
	}

	// The vendored preact/signals runtime (shared with v1) — bundled in, so the
	// v2 app is self-contained and runs under the same strict `script-src 'self'`.
	vendorAbs := func(rel string) string {
		p, err := filepath.Abs(filepath.Join(repoRoot, rel))
		if err != nil || func() bool { _, e := os.Stat(p); return e != nil }() {
			fmt.Fprintf(os.Stderr, "vendored dep missing: %s\n", rel)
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

	// Entry points: the JS app (main → main.js + main.css) plus one standalone
	// CSS entry per hub (emitted flat as <hub>.css).
	entries := []api.EntryPoint{{InputPath: entryMain, OutputPath: "main"}}
	for _, hub := range []string{"pulse", "spend", "levers", "rollouts", "fleet", "trust", "org"} {
		entries = append(entries, api.EntryPoint{
			InputPath:  filepath.Join(src, "views", hub+".css"),
			OutputPath: hub,
		})
	}
	// ui-kit CSS chunks (W1): each primitive group ships a standalone CSS entry
	// injected on first mount by web2/src/ui/kitcss.ts (never on any hub's first
	// paint). 'kit' is the /v2/kit gallery's own layout. Same standalone-entry
	// pattern as the hub CSS above.
	for _, group := range []string{"table", "chart", "overlay", "controls", "kit"} {
		entries = append(entries, api.EntryPoint{
			InputPath:  filepath.Join(src, "ui", group+".css"),
			OutputPath: group,
		})
	}

	fmt.Fprintf(os.Stderr, "Building SPA v2:\n  repo: %s\n  dist: %s\n", repoRoot, distDir)
	result := api.Build(api.BuildOptions{
		EntryPointsAdvanced: entries,
		Outdir:              distDir,
		Bundle:              true,
		Write:               true,
		MinifyWhitespace:    true,
		MinifyIdentifiers:   true,
		MinifySyntax:        true,
		Sourcemap:           api.SourceMapExternal,
		Format:              api.FormatESModule,
		Splitting:           true, // lazy hub JS chunks (router import()s)
		Loader: map[string]api.Loader{
			".tsx": api.LoaderTSX,
			".ts":  api.LoaderTS,
		},
		JSX:             api.JSXAutomatic,
		JSXImportSource: "preact",
		Alias:           aliases,
		EntryNames:      "[name]",
		ChunkNames:      "chunks/[name]-[hash]",
		LogLevel:        api.LogLevelInfo,
	})

	fmt.Fprintf(os.Stderr, "Build complete: %d errors, %d warnings\n", len(result.Errors), len(result.Warnings))
	for _, e := range result.Errors {
		fmt.Fprintf(os.Stderr, "  error: %v\n", e)
	}
	if len(result.Errors) > 0 {
		os.Exit(1)
	}
	if ents, err := os.ReadDir(distDir); err == nil {
		for _, e := range ents {
			if !e.IsDir() {
				if info, err := e.Info(); err == nil {
					fmt.Printf("SPA v2: %s (%d bytes)\n", e.Name(), info.Size())
				}
			}
		}
	}
	fmt.Fprintln(os.Stderr, "SPA v2 build complete")
}
