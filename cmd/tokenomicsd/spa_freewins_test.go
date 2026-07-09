package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// TestSPAFreeWins is the VAL-SPA-FREEWINS-001 render proof: it bundles
// web/test/freewins_check.ts (a node-side preact render harness over the REAL
// view modules, with the minimal DOM shim) using the same vendored-preact
// aliases as the production build, and executes it under node. The check
// asserts, against a call-recording fetch fixture, the four free-win controls
// wired by revamp B2 (dossier .deify/revamp-A3-spa-functional.md G1-G4):
//   - config rollback (POST /v1/configs/{id}/rollback), device revoke
//     (POST /v1/devs/{id}/revoke), consent revoke (POST /v1/consent
//     action:"revoke"), and break-glass (POST /v1/auth/break-glass) each open a
//     ConfirmDialog BEFORE the endpoint fires; Cancel aborts without invoking,
//     Confirm fires exactly once (Enter in the break-glass input confirms too);
//   - success AND server-error outcomes surface inline (config notice, detail
//     action note, break-glass error line);
//   - a successful break-glass re-reads /v1/me and flips Session.break_glass —
//     the session flag path (web/src/session.tsx).
func TestSPAFreeWins(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not in PATH (required for the SPA free-wins render check): %v", err)
	}

	repoRoot := "../.."
	entry, err := filepath.Abs(filepath.Join(repoRoot, "web/test/freewins_check.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(entry); err != nil {
		t.Fatalf("freewins_check.ts missing: %v", err)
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
		t.Fatal("bundling freewins_check.ts failed")
	}

	bundle := filepath.Join(t.TempDir(), "freewins_check.mjs")
	if err := os.WriteFile(bundle, res.OutputFiles[0].Contents, 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(node, bundle).CombinedOutput()
	if err != nil {
		t.Fatalf("free-wins render check failed:\n%s\nerr: %v", out, err)
	}
	t.Logf("node: %s", out)
}
