package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// TestSPAConfigLintGuard is the VAL-CONFIG-LINTGUARD-001 render proof: it
// bundles web/test/lintguard_check.ts (a node-side preact render harness over
// the REAL configs view, with the minimal DOM shim) using the same
// vendored-preact aliases as the production build, and executes it under node.
// Against a call-recording fetch fixture it asserts, per the contract's
// Evidence clause (dossier .deify/revamp-A4-design-spec.md R1-6):
//   - Save is disabled while the client lint fails (configs.tsx block-save) AND
//     a forced click never reaches POST /v1/configs;
//   - the editing/dirty indicator appears after an edit and clears on save;
//   - navigate-away with unsaved edits is guarded (router navGuard confirm:
//     decline aborts, accept proceeds; beforeunload preventDefaults while
//     dirty), and a clean editor passes both unprompted.
func TestSPAConfigLintGuard(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not in PATH (required for the SPA lint-guard render check): %v", err)
	}

	repoRoot := "../.."
	entry, err := filepath.Abs(filepath.Join(repoRoot, "web/test/lintguard_check.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(entry); err != nil {
		t.Fatalf("lintguard_check.ts missing: %v", err)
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
		t.Fatal("bundling lintguard_check.ts failed")
	}

	bundle := filepath.Join(t.TempDir(), "lintguard_check.mjs")
	if err := os.WriteFile(bundle, res.OutputFiles[0].Contents, 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(node, bundle).CombinedOutput()
	if err != nil {
		t.Fatalf("lint-guard render check failed:\n%s\nerr: %v", out, err)
	}
	t.Logf("node: %s", out)
}
