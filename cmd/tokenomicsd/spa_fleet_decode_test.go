package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// TestSPAFleetDecodeFailClosed proves VAL-FLEET-014 on the real SPA decode
// target: it compiles web/test/fleet_decode_check.ts (which imports the
// production web/src/fleetmodel.ts) with the same esbuild toolchain the SPA
// build uses and executes it under node. The check asserts an unrecognized
// `consents.status` decodes fail-closed to `revoked` — the device is treated
// as consent-absent (panels gated, EXCLUDED from the aggregate, off-state
// rendered), never as granted (P18/P20).
func TestSPAFleetDecodeFailClosed(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not in PATH (required for the SPA decode check): %v", err)
	}

	entry, err := filepath.Abs("../../web/test/fleet_decode_check.ts")
	if err != nil {
		t.Fatalf("abs entry: %v", err)
	}
	if _, err := os.Stat(entry); err != nil {
		t.Fatalf("fleet_decode_check.ts missing: %v", err)
	}

	out := filepath.Join(t.TempDir(), "fleet_decode_check.mjs")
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
		t.Fatalf("fleet decode fail-closed check failed:\n%s\nerr: %v", outBytes, err)
	}
	t.Logf("node: %s", outBytes)
}
