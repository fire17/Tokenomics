package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// TestSPALoadErrorStates is the VAL-SPA-LOADERR-001 render proof: it bundles
// web/test/loaderr_check.ts (a node-side preact render harness over the REAL
// view modules, with a minimal DOM shim) using the same vendored-preact aliases
// as the production build, and executes it under node. The check asserts:
//   - a loading state renders during a pending fetch in suggestions, deploy,
//     home and configs;
//   - an injected fetch error renders the shared <LoadError> with a working
//     Retry affordance and is NOT collapsed into an empty state (usage view);
//   - a thrown view is caught by <ErrorBoundary> and shows a recoverable
//     fallback instead of blanking the app.
func TestSPALoadErrorStates(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not in PATH (required for the SPA load/error render check): %v", err)
	}

	repoRoot := "../.."
	entry, err := filepath.Abs(filepath.Join(repoRoot, "web/test/loaderr_check.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(entry); err != nil {
		t.Fatalf("loaderr_check.ts missing: %v", err)
	}
	vendor := func(rel string) string {
		p, aerr := filepath.Abs(filepath.Join(repoRoot, rel))
		if aerr != nil {
			t.Fatal(aerr)
		}
		return p
	}
	// Same vendored preact/signals aliases the SPA build uses (web.go), so the
	// bundle exercises the real code path with no CDN/import-map.
	aliases := map[string]string{
		"preact":               vendor("web/vendor/preact/preact.module.js"),
		"preact/hooks":         vendor("web/vendor/preact-hooks/hooks.module.js"),
		"preact/jsx-runtime":   vendor("web/vendor/preact-jsx-runtime/jsxRuntime.module.js"),
		"@preact/signals":      vendor("web/vendor/signals/signals.module.js"),
		"@preact/signals-core": vendor("web/vendor/signals-core/signals-core.module.js"),
	}

	res := esbuild.Build(esbuild.BuildOptions{
		EntryPoints:     []string{entry},
		Bundle:          true,
		Write:           false,
		Format:          esbuild.FormatESModule,
		Platform:        esbuild.PlatformNode,
		Alias:           aliases,
		JSX:             esbuild.JSXAutomatic,
		JSXImportSource: "preact",
		Loader:          map[string]esbuild.Loader{".tsx": esbuild.LoaderTSX, ".ts": esbuild.LoaderTS},
	})
	if len(res.Errors) > 0 {
		for _, e := range res.Errors {
			t.Errorf("esbuild: %s", e.Text)
		}
		t.Fatal("bundling loaderr_check.ts failed")
	}

	bundle := filepath.Join(t.TempDir(), "loaderr_check.mjs")
	if err := os.WriteFile(bundle, res.OutputFiles[0].Contents, 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(node, bundle).CombinedOutput()
	if err != nil {
		t.Fatalf("load/error render check failed:\n%s\nerr: %v", out, err)
	}
	t.Logf("node: %s", out)

	// The global boundary must actually WRAP the routed views (app.tsx), not
	// just exist as a component — otherwise an eager-view throw still blanks
	// the app. Cheap source-level wiring assert.
	appSrc, err := os.ReadFile(vendor("web/src/app.tsx"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(appSrc), "<ErrorBoundary>") {
		t.Error("app.tsx no longer wraps the app in <ErrorBoundary> (VAL-SPA-LOADERR-001)")
	}
}
