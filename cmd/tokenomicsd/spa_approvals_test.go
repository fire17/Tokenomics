package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// TestSPAApprovalsInbox is the VAL-SPA-APPROVALS-INBOX-001 render proof: it
// bundles web/test/approvals_check.ts (a node-side preact render harness over
// the REAL ApprovalsView module, with the minimal DOM shim) using the same
// vendored-preact aliases as the production build, and executes it under node.
// Against a call-recording fetch fixture the check asserts (dossier
// .deify/revamp-A3-spa-functional.md "Approvals fragmented" + quick-win 2):
//   - the ONE inbox aggregates pending approvals seeded by five DISTINCT
//     server flows (org-default-set, deploy, freeze, release, assignment) in a
//     single rendered surface, excluding resolved approvals;
//   - every row exposes co-sign AND reject, with the self co-sign guard
//     stated and reject-of-own-request still available;
//   - each approval's expiry/freshness state renders: countdown with urgency
//     steps, terminal expired state disabling both actions, absent expires_at
//     = migration-safe no-expiry, and a raced co-sign 409 surfacing the
//     expired note inline (ties VAL-APPROVAL-EXPIRY-001);
//   - both actions drive the single client (POST /approvals/{id}/approve and
//     /reject exactly once each).
func TestSPAApprovalsInbox(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not in PATH (required for the SPA approvals render check): %v", err)
	}

	repoRoot := "../.."
	entry, err := filepath.Abs(filepath.Join(repoRoot, "web/test/approvals_check.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(entry); err != nil {
		t.Fatalf("approvals_check.ts missing: %v", err)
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
		t.Fatal("bundling approvals_check.ts failed")
	}

	bundle := filepath.Join(t.TempDir(), "approvals_check.mjs")
	if err := os.WriteFile(bundle, res.OutputFiles[0].Contents, 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(node, bundle).CombinedOutput()
	if err != nil {
		t.Fatalf("approvals inbox render check failed:\n%s\nerr: %v", out, err)
	}
	t.Logf("node: %s", out)
}

// TestSPAApprovalsSingleClient is the source guard for the "one approvals
// client module" half of VAL-SPA-APPROVALS-INBOX-001: the duplicate pair the
// dossier flagged (config/api.ts getApprovals/approveApproval vs api.ts
// listApprovals/approveApproval/rejectApproval) must stay collapsed into
// web/src/api.ts alone. Any other module under web/src that fetches the
// /approvals endpoints directly reintroduces the fragmentation.
func TestSPAApprovalsSingleClient(t *testing.T) {
	srcDir, err := filepath.Abs(filepath.Join("../..", "web/src"))
	if err != nil {
		t.Fatal(err)
	}
	canonical := filepath.Join(srcDir, "api.ts")

	// A direct /approvals fetch outside the canonical client. String-literal
	// match (quoted '/approvals') so JSX data attributes and comments about the
	// route name don't false-positive.
	direct := regexp.MustCompile(`['"` + "`" + `]/approvals`)

	var offenders []string
	walkErr := filepath.Walk(srcDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		switch filepath.Ext(path) {
		case ".ts", ".tsx":
		default:
			return nil
		}
		if path == canonical {
			return nil
		}
		// router.tsx maps the '/approvals' SPA route path — that is navigation,
		// not an API client; the API base prefix ('/v1') only exists in api.ts.
		if filepath.Base(path) == "router.tsx" {
			return nil
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		if direct.Match(b) {
			rel, _ := filepath.Rel(srcDir, path)
			offenders = append(offenders, rel)
		}
		return nil
	})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
	if len(offenders) > 0 {
		t.Fatalf("duplicate approvals client: these modules hit /approvals endpoints outside web/src/api.ts: %v", offenders)
	}

	// The canonical module itself must still export the unified trio.
	b, err := os.ReadFile(canonical)
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range []string{"listApprovals", "approveApproval", "rejectApproval"} {
		re := regexp.MustCompile(`export\s+(async\s+)?function\s+` + fn + `\b`)
		if !re.Match(b) {
			t.Errorf("web/src/api.ts no longer exports %s — the unified approvals client is broken", fn)
		}
	}
}
