package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// TestSPADeployLogic proves the deploy/approval/suggestion SPA logic
// (VAL-DEPLOY-001..015) on the REAL production module web/src/deploy/model.ts: it
// compiles web/test/deploy_check.ts with the same esbuild toolchain the SPA build
// uses and executes it under node. The check exercises the AssignWizard payload
// builder (single-dev vs fleet-wide target, periodic cadence + window policy), the
// submit-gating form validation, the verbatim cadence + next_deploy_at rendering,
// the deploy-window summary, the four-eyes self-approval control (a requester can
// never approve their own request), the freeze/offline deploy gating, and the
// suggestion authored-rec verbatim projection. It is the browser-independent logic
// floor for the DEPLOY-* contracts.
func TestSPADeployLogic(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not in PATH (required for the SPA deploy check): %v", err)
	}

	entry, err := filepath.Abs("../../web/test/deploy_check.ts")
	if err != nil {
		t.Fatalf("abs entry: %v", err)
	}
	if _, err := os.Stat(entry); err != nil {
		t.Fatalf("deploy_check.ts missing: %v", err)
	}

	out := filepath.Join(t.TempDir(), "deploy_check.mjs")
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
		t.Fatalf("deploy logic check failed:\n%s\nerr: %v", outBytes, err)
	}
	t.Logf("node: %s", outBytes)
}
