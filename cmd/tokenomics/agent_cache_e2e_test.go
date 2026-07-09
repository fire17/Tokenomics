package main

// VAL-AGENT-CACHE-CONST-001 — `agent sync`'s write path and `apply --from-cache`'s
// read path resolve the SAME desired-state cache location through the one shared
// safeio-routed resolver (agentStateDir, agent.go:57; enterpriseDesiredCachePath,
// agent.go:70 — byte-equality of the two is pinned by
// TestEnterpriseDesiredCachePath_AgreesWithSyncWriter in agent_cache_path_test.go).
//
// Two proofs here, matching the contract's Evidence clause:
//  1. A real-CLI sync→apply round trip with HOME UNSET: `agent sync` (default
//     state dir, no --state) writes desired.json, then `apply --from-cache`
//     consumes that just-written file and converges (exit 5, the
//     converged-from-cache advisory; contract allows 0 or 5).
//  2. A grep guard over the sources: apply's from-cache read resolves via the
//     shared safeio constant and neither headless.go nor agent.go references
//     os.Getenv("HOME"), os.UserHomeDir, or a CWD fallback (os.Getwd / a bare
//     relative desired.json path).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"tokenomics/internal/wire"
)

// TestAgentSyncThenApplyFromCache_HOMEUnset drives the real CLI surface (run())
// end-to-end: sync writes the cache into the DEFAULT state dir, apply reads it
// back — with HOME unset, so neither leg may depend on $HOME (XDG_CONFIG_HOME
// carries the config root, per safeio.ConfigDir).
func TestAgentSyncThenApplyFromCache_HOMEUnset(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", "") // registers restore-on-cleanup…
	os.Unsetenv("HOME")  // …then truly unset it for the test body

	stateDir, err := agentStateDir()
	if err != nil {
		t.Fatalf("agentStateDir with HOME unset: %v", err)
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Trust pins + a signed DesiredState whose policy converges against an
	// absent tool (desired:false ⇒ optional ⇒ compliant). The tool id is unique
	// to this test so apply's per_rec output proves it consumed THIS unit.
	rootPub, _, subPub, subPriv := rootAndSub()
	writeTrust(t, stateDir, pinnedTrust(rootPub, subPub, 1), 1)
	unit := mustSign(wire.DesiredState{
		SchemaVersion: "ds1", ConfigID: "cfg-cache-const-e2e", Rev: "r-e2e", Version: 7,
		Policy: wire.Policy{Version: 2, Tools: []wire.ToolPolicy{
			{ID: "cache-const-proof-tool", Desired: boolPtr(false)},
		}},
	}, "subkey-1", subPriv)
	srv := (&desiredHTTP{unit: unit}).serve()
	defer srv.Close()

	// Leg 1: `agent sync` through the real CLI dispatch, DEFAULT state dir.
	code, _, syncErr := captureRun(t, "agent", "sync", "--server", srv.URL)
	if code != 0 {
		t.Fatalf("agent sync exit=%d want 0; stderr=%s", code, syncErr)
	}
	cachePath := filepath.Join(stateDir, desiredCacheFile)
	cached, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatalf("sync did not write %s: %v", cachePath, err)
	}
	var got wire.DesiredState
	if err := json.Unmarshal(cached, &got); err != nil || got.ConfigID != "cfg-cache-const-e2e" {
		t.Fatalf("cached desired.json wrong unit: config_id=%q err=%v", got.ConfigID, err)
	}

	// Leg 2: `apply --from-cache` must resolve the SAME path and consume the
	// just-written unit. Snapshot seam pins detection (tool absent ⇒ converged).
	injectApplySnapshot(t, applyFixtureSnapshot(catEntry("cache-const-proof-tool", false)))
	code, out, errOut := captureRun(t, "apply", "--from-cache", "--json")
	if code != 5 && code != 0 { // contract: converged, exit 0 or 5
		t.Fatalf("apply --from-cache exit=%d want 0 or 5; stderr=%s", code, errOut)
	}
	rec := parseReconcile(t, out)
	if rec["from_cache"] != true {
		t.Errorf("reconcile.from_cache=%v want true", rec["from_cache"])
	}
	if rec["converged"] != true {
		t.Errorf("reconcile.converged=%v want true", rec["converged"])
	}
	if !strings.Contains(out, "cache-const-proof-tool") {
		t.Errorf("apply output does not reference the just-synced unit's tool; out=%s", out)
	}
}

// TestApplyFromCacheReadPath_GrepGuard is the contract's grep assertion: the
// from-cache read path (headless.go) resolves through the shared safeio
// resolver, and neither it nor the resolver's home (agent.go) references
// os.Getenv("HOME"), os.UserHomeDir, or a CWD fallback.
func TestApplyFromCacheReadPath_GrepGuard(t *testing.T) {
	headless, err := os.ReadFile("headless.go")
	if err != nil {
		t.Fatal(err)
	}
	agent, err := os.ReadFile("agent.go")
	if err != nil {
		t.Fatal(err)
	}

	// Positive: apply's --from-cache branch calls the shared resolver.
	fromCacheBlock := regexp.MustCompile(`(?s)if fromCache \{.*?enterpriseDesiredCachePath\(\)`)
	if !fromCacheBlock.Match(headless) {
		t.Error("headless.go: from-cache branch does not resolve via enterpriseDesiredCachePath()")
	}
	// Positive: the resolver routes through safeio (XDG-aware, escape-guarded).
	if !strings.Contains(string(agent), "safeio.ConfigPath(filepath.Join(\"agent\", desiredCacheFile))") {
		t.Error("agent.go: enterpriseDesiredCachePath no longer routes through safeio.ConfigPath")
	}
	if !strings.Contains(string(agent), "safeio.ConfigDir()") {
		t.Error("agent.go: agentStateDir no longer routes through safeio.ConfigDir")
	}

	// Negative: no raw HOME reads and no CWD fallback anywhere on either file.
	for name, src := range map[string]string{"headless.go": string(headless), "agent.go": string(agent)} {
		for _, forbidden := range []string{`os.Getenv("HOME")`, "os.UserHomeDir", "os.Getwd"} {
			if strings.Contains(src, forbidden) {
				t.Errorf("%s references %s — the cache path must resolve only via safeio", name, forbidden)
			}
		}
	}
	// Negative: no relative-path fallback to desired.json in the reader (every
	// desiredCacheFile use in headless.go must come from the resolver, not a
	// bare filepath.Join CWD construction).
	if regexp.MustCompile(`filepath\.Join\([^)]*desiredCacheFile`).Match(headless) {
		t.Error("headless.go joins desiredCacheFile itself — must use enterpriseDesiredCachePath()")
	}
}
