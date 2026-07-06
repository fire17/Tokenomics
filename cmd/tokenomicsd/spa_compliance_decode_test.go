package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// TestSPAComplianceDecode proves VAL-FLEET-020 on the real SPA decode target: it
// compiles web/test/compliance_decode_check.ts (which imports the production
// web/src/detail.types.ts) with the same esbuild toolchain the SPA build uses and
// runs it under node. The check asserts the compliance panel decodes a cr2
// policy.CentralReport whose reconcile.per_rec is []RecOutcome{ state enum;
// known/detected/compliant/pending_restart bool }, and that the phantom
// applyplan.Report / {desired, detected string} shape is structurally rejected.
func TestSPAComplianceDecode(t *testing.T) {
	runSPADecodeCheck(t, "../../web/test/compliance_decode_check.ts", "compliance_decode_check.mjs")
}

// runSPADecodeCheck esbuilds a SPA decode-check .ts (importing the production
// source) and executes it under node, failing the test on a non-zero exit.
func runSPADecodeCheck(t *testing.T, entryRel, outName string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not in PATH (required for the SPA decode check): %v", err)
	}
	entry, err := filepath.Abs(entryRel)
	if err != nil {
		t.Fatalf("abs entry: %v", err)
	}
	if _, err := os.Stat(entry); err != nil {
		t.Fatalf("%s missing: %v", entryRel, err)
	}
	out := filepath.Join(t.TempDir(), outName)
	result := esbuild.Build(esbuild.BuildOptions{
		EntryPoints: []string{entry},
		Outfile:     out,
		Bundle:      true,
		Write:       true,
		Format:      esbuild.FormatESModule,
		Platform:    esbuild.PlatformNode,
		Loader:      map[string]esbuild.Loader{".ts": esbuild.LoaderTS},
	})
	if len(result.Errors) > 0 {
		t.Fatalf("esbuild: %v", result.Errors)
	}
	cmd := exec.Command(node, out)
	outBytes, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("decode check failed:\n%s\nerr: %v", outBytes, err)
	}
	t.Logf("node: %s", outBytes)
}
