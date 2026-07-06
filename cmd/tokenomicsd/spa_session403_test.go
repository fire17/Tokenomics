package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// harness403 drives the REAL web/src/api.ts + session.tsx modules: it mocks
// global fetch so every non-/v1/me request 403s (as if the principal was demoted
// mid-session), fires a concurrent burst of requests, and reports how many times
// GET /v1/me was refetched. VAL-SPA-014 requires EXACTLY one.
const harness403 = `
import { apiFetch } from './api.js';
import { sessionState, refreshSession } from './session.js';

let meCount = 0;
let forbiddenCount = 0;

globalThis.fetch = async (url, _opts) => {
  const u = String(url);
  if (u.endsWith('/v1/me')) {
    meCount++;
    return new Response(
      JSON.stringify({ sub: 'u1', role: 'viewer', capabilities: ['read'], csrf_token: 'refreshed' }),
      { status: 200, headers: { 'Content-Type': 'application/json' } },
    );
  }
  forbiddenCount++;
  return new Response(JSON.stringify({ error: 'forbidden' }), { status: 403 });
};

// A burst of concurrent requests that all 403 (role changed server-side).
const N = 6;
const results = await Promise.all(
  Array.from({ length: N }, () => apiFetch('/configs', { method: 'GET' })),
);
// Let the single coalesced /v1/me refresh settle.
await new Promise((r) => setTimeout(r, 60));

const all403 = results.every((r) => r.status === 403);
const roleRefreshed = sessionState.value && sessionState.value.role === 'viewer';
const out = { meCount, forbiddenCount, all403, roleRefreshed };
console.log('RESULT ' + JSON.stringify(out));

// A second, later 403 within the debounce window must NOT re-hit /v1/me.
await apiFetch('/configs', { method: 'GET' });
await new Promise((r) => setTimeout(r, 60));
console.log('DEBOUNCE ' + JSON.stringify({ meCount }));
`

// TestSPASession403RefreshesRoleOnce is the VAL-SPA-014 logic test: it runs the
// real api/session modules under node with a mocked fetch and proves a burst of
// mid-session 403s triggers EXACTLY ONE GET /v1/me role refresh (coalesced), and
// a later 403 within the debounce window does not re-hit /v1/me.
func TestSPASession403RefreshesRoleOnce(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping SPA session-403 logic test")
	}

	repoRoot := "../.." // cmd/tokenomicsd → repo root
	webSrc, err := filepath.Abs(filepath.Join(repoRoot, "web/src"))
	if err != nil {
		t.Fatal(err)
	}
	vendor := func(rel string) string {
		p, aerr := filepath.Abs(filepath.Join(repoRoot, rel))
		if aerr != nil {
			t.Fatal(aerr)
		}
		return p
	}
	// Same vendored preact/signals aliases the SPA build uses (web.go), so the
	// bundle is the real code path with no CDN/import-map.
	aliases := map[string]string{
		"preact":               vendor("web/vendor/preact/preact.module.js"),
		"preact/hooks":         vendor("web/vendor/preact-hooks/hooks.module.js"),
		"preact/jsx-runtime":   vendor("web/vendor/preact-jsx-runtime/jsxRuntime.module.js"),
		"@preact/signals":      vendor("web/vendor/signals/signals.module.js"),
		"@preact/signals-core": vendor("web/vendor/signals-core/signals-core.module.js"),
	}

	res := esbuild.Build(esbuild.BuildOptions{
		Stdin: &esbuild.StdinOptions{
			Contents:   harness403,
			ResolveDir: webSrc,
			Sourcefile: "session403_harness.ts",
			Loader:     esbuild.LoaderTS,
		},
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
		t.Fatal("bundling the 403 harness failed")
	}

	bundle := filepath.Join(t.TempDir(), "harness.mjs")
	if err := os.WriteFile(bundle, res.OutputFiles[0].Contents, 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(node, bundle).CombinedOutput()
	if err != nil {
		t.Fatalf("node run failed: %v\n%s", err, out)
	}

	var result struct {
		MeCount        int  `json:"meCount"`
		ForbiddenCount int  `json:"forbiddenCount"`
		All403         bool `json:"all403"`
		RoleRefreshed  bool `json:"roleRefreshed"`
	}
	var debounce struct {
		MeCount int `json:"meCount"`
	}
	for _, line := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(line, "RESULT "); ok {
			if jerr := json.Unmarshal([]byte(v), &result); jerr != nil {
				t.Fatalf("parse RESULT %q: %v", v, jerr)
			}
		}
		if v, ok := strings.CutPrefix(line, "DEBOUNCE "); ok {
			if jerr := json.Unmarshal([]byte(v), &debounce); jerr != nil {
				t.Fatalf("parse DEBOUNCE %q: %v", v, jerr)
			}
		}
	}
	t.Logf("node output:\n%s", out)

	if !result.All403 {
		t.Error("not every mutation returned 403 to the caller (the 403 must still surface for the inline error)")
	}
	if result.ForbiddenCount != 6 {
		t.Errorf("forbidden requests = %d, want 6 (the burst)", result.ForbiddenCount)
	}
	if result.MeCount != 1 {
		t.Errorf("GET /v1/me refetch count = %d, want EXACTLY 1 (coalesced burst) — VAL-SPA-014", result.MeCount)
	}
	if !result.RoleRefreshed {
		t.Error("sessionState.role was not refreshed from /v1/me after the 403")
	}
	if debounce.MeCount != 1 {
		t.Errorf("a later 403 within the debounce window re-hit /v1/me (count now %d, want still 1)", debounce.MeCount)
	}
}
