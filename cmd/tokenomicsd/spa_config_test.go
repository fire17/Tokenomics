package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// TestSPAConfigEditorLogic proves the config-editor SPA logic (VAL-CONFIG-006..018)
// on the REAL production modules: it compiles web/test/config_check.ts (which
// imports web/src/config/model.ts + preview.ts) with the same esbuild toolchain
// the SPA build uses and executes it under node. The check exercises the
// SchemaForm generation, the raw-tab unknown-field round-trip, the client lint
// gate, the 250ms debounce + single-flight AbortController cancel, the grouped
// diff render (incl. unknown-kind/op skip), the verbatim DeltaPill/formula, the
// affected count, the no-spend caveat, the aggregate arc, the RES-4 sensitivity
// keys, and the LRU-128 config-rev cache. It is the browser-independent logic
// floor for the CONFIG-* contracts.
func TestSPAConfigEditorLogic(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not in PATH (required for the SPA config-editor check): %v", err)
	}

	entry, err := filepath.Abs("../../web/test/config_check.ts")
	if err != nil {
		t.Fatalf("abs entry: %v", err)
	}
	if _, err := os.Stat(entry); err != nil {
		t.Fatalf("config_check.ts missing: %v", err)
	}

	out := filepath.Join(t.TempDir(), "config_check.mjs")
	result := esbuild.Build(esbuild.BuildOptions{
		EntryPoints: []string{entry},
		Outfile:     out,
		Bundle:      true,
		Write:       true,
		Format:      esbuild.FormatESModule,
		Platform:    esbuild.PlatformNode,
		Loader: map[string]esbuild.Loader{
			".ts":  esbuild.LoaderTS,
			".tsx": esbuild.LoaderTSX,
		},
	})
	if len(result.Errors) > 0 {
		t.Fatalf("esbuild: %v", result.Errors)
	}

	cmd := exec.Command(node, out)
	outBytes, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("config-editor logic check failed:\n%s\nerr: %v", outBytes, err)
	}
	t.Logf("node: %s", outBytes)
}
