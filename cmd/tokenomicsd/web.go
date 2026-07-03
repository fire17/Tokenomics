// +build ignore

package main

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"

	"github.com/evanw/esbuild/pkg/api"
)

func main() {
	// Build the SPA using esbuild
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

	if err := os.MkdirAll(distDir, 0755); err != nil {
		fmt.Fprintf(os.Stderr, "create dist: %v\n", err)
		os.Exit(1)
	}

	entryPoint := filepath.Join(repoRoot, "web/src/main.tsx")
	if _, err := os.Stat(entryPoint); err != nil {
		fmt.Fprintf(os.Stderr, "entry point not found: %s\n", entryPoint)
		os.Exit(1)
	}

	fmt.Fprintf(os.Stderr, "Building SPA:\n  repo: %s\n  entry: %s\n  dist: %s\n", repoRoot, entryPoint, distDir)

	// Verify the entry point exists
	info, err := os.Stat(entryPoint)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: entry point stat failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "  entry exists: %v bytes\n", info.Size())

	result := api.Build(api.BuildOptions{
		EntryPoints: []string{entryPoint},
		Outdir:      distDir,
		Bundle:      true,
		Write:       true,  // Actually write files to disk
		MinifyWhitespace:  true,
		MinifyIdentifiers: true,
		MinifySyntax:      true,
		Sourcemap:   api.SourceMapExternal,
		Format:      api.FormatESModule,
		Loader: map[string]api.Loader{
			".tsx": api.LoaderTSX,
			".ts":  api.LoaderTS,
		},
		JSX:      api.JSXAutomatic,
		JSXImportSource: "preact",
		// Mark preact ecosystem as external (loaded from CDN/import-map)
		External: []string{"preact", "@preact/signals", "@preact/*"},
		// Content-hashing for immutable caching
		EntryNames: "[name]-[hash]",
		LogLevel: api.LogLevelInfo,
	})

	fmt.Fprintf(os.Stderr, "Build complete: %d errors, %d warnings\n", len(result.Errors), len(result.Warnings))

	// Check what was actually created
	if entries, err := os.ReadDir(distDir); err == nil {
		fmt.Fprintf(os.Stderr, "Files in dist:\n")
		for _, e := range entries {
			info, _ := e.Info()
			fmt.Fprintf(os.Stderr, "  %s (%d bytes)\n", e.Name(), info.Size())
		}
	} else {
		fmt.Fprintf(os.Stderr, "Failed to list dist dir: %v\n", err)
	}

	if len(result.Errors) > 0 || len(result.Warnings) > 0 {
		if len(result.Errors) > 0 {
			fmt.Fprintf(os.Stderr, "esbuild errors:\n")
			for _, err := range result.Errors {
				fmt.Fprintf(os.Stderr, "  %v\n", err)
			}
		}
		if len(result.Warnings) > 0 {
			fmt.Fprintf(os.Stderr, "esbuild warnings:\n")
			for _, warn := range result.Warnings {
				fmt.Fprintf(os.Stderr, "  %v\n", warn)
			}
		}
		if len(result.Errors) > 0 {
			os.Exit(1)
		}
	}

	// Write the bundle size report and update index.html
	if entries, err := os.ReadDir(distDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() && filepath.Ext(e.Name()) == ".js" {
				info, _ := e.Info()
				fmt.Printf("SPA bundle: %s (%d bytes)\n", e.Name(), info.Size())
			}
		}
	}

	// Update the index.html to reference the built bundle
	indexPath := filepath.Join(repoRoot, "cmd/tokenomicsd/spa/index.html")
	if err := updateIndexHTML(indexPath, distDir); err != nil {
		fmt.Fprintf(os.Stderr, "update index.html: %v\n", err)
		os.Exit(1)
	}

	fmt.Fprintf(os.Stderr, "SPA build complete\n")
}

func updateIndexHTML(indexPath string, distDir string) error {
	// Find the built bundle file
	var bundleFile, cssFile string

	entries, err := os.ReadDir(distDir)
	if err != nil {
		return err
	}

	for _, e := range entries {
		if !e.IsDir() {
			name := e.Name()
			if filepath.Ext(name) == ".js" && bundleFile == "" {
				bundleFile = name
			} else if filepath.Ext(name) == ".css" && cssFile == "" {
				cssFile = name
			}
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

	// Generate index.html with the built bundle reference
	// The bundle is in dist/ subdirectory, so reference it with /dist/ prefix
	html := fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>Tokenomics Admin</title>
  <meta name="color-scheme" content="light dark" />
  %s
  <script type="importmap">
  {
    "imports": {
      "preact": "https://esm.sh/preact@10.19.2",
      "preact/": "https://esm.sh/preact@10.19.2/",
      "@preact/signals": "https://esm.sh/@preact/signals@1.2.2"
    }
  }
  </script>
</head>
<body>
  <main id="app"></main>
  <script type="module" src="/dist/%s" integrity="%s"></script>
</body>
</html>
`, cssRef(cssFile), bundleFile, sri)

	return os.WriteFile(indexPath, []byte(html), 0644)
}

func cssRef(cssFile string) string {
	if cssFile == "" {
		return ""
	}
	return fmt.Sprintf(`  <link rel="stylesheet" href="/dist/%s" />`, cssFile)
}

func base64SRI(data []byte) string {
	hash := sha256.Sum256(data)
	return base64.StdEncoding.EncodeToString(hash[:])
}
