package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// TestSPASeqInt64Decode proves VAL-SPA-029 on the real SPA decode target: it
// compiles web/test/seq_check.ts (which imports the production web/src/wire.ts)
// with the same esbuild toolchain the SPA build uses and executes it under
// node. The check asserts seq decodes as a SIGNED 64-bit bigint — 0 = the
// unsent-local sentinel, 2^53+1 and int64-max survive exactly (a float64
// `number` or uint64 typing would fail).
func TestSPASeqInt64Decode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not in PATH (required for the SPA decode check): %v", err)
	}

	entry, err := filepath.Abs("../../web/test/seq_check.ts")
	if err != nil {
		t.Fatalf("abs entry: %v", err)
	}
	if _, err := os.Stat(entry); err != nil {
		t.Fatalf("seq_check.ts missing: %v", err)
	}

	out := filepath.Join(t.TempDir(), "seq_check.mjs")
	result := esbuild.Build(esbuild.BuildOptions{
		EntryPoints: []string{entry},
		Outfile:     out,
		Bundle:      true,
		Write:       true,
		Format:      esbuild.FormatESModule,
		Platform:    esbuild.PlatformNode,
		Loader: map[string]esbuild.Loader{
			".ts": esbuild.LoaderTS,
		},
	})
	if len(result.Errors) > 0 {
		t.Fatalf("esbuild: %v", result.Errors)
	}

	cmd := exec.Command(node, out)
	outBytes, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("seq int64 decode check failed:\n%s\nerr: %v", outBytes, err)
	}
	t.Logf("node: %s", outBytes)
}
