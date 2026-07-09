package main

import (
	"path/filepath"
	"testing"
)

// The sync WRITER and the apply --from-cache READER must resolve the SAME
// desired.json path (B1: the severed sync→apply handoff). sync writes
// filepath.Join(<default state dir>, desiredCacheFile); apply reads
// enterpriseDesiredCachePath(). This pins that they are byte-identical, honoring
// $XDG_CONFIG_HOME (VAL-SAFETY-001) — so they can never drift back apart.
func TestEnterpriseDesiredCachePath_AgreesWithSyncWriter(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	stateDir, err := agentStateDir()
	if err != nil {
		t.Fatalf("agentStateDir: %v", err)
	}
	syncWrites := filepath.Join(stateDir, desiredCacheFile) // exactly what runAgentSync writes

	applyReads, err := enterpriseDesiredCachePath()
	if err != nil {
		t.Fatalf("enterpriseDesiredCachePath: %v", err)
	}
	if applyReads != syncWrites {
		t.Fatalf("cache path mismatch — apply reads %q but sync writes %q", applyReads, syncWrites)
	}
}
