package engine

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tokenomics/internal/core/snapshot"
)

// canonicalSystem is the fixed, platform-independent System block substituted into
// the golden snapshot so the artifact is byte-stable ACROSS PLATFORMS: the real
// System fields (OS/Arch/Hostname/GoVersion) are host-derived and legitimately
// vary, so they are normalized to sentinels here. Everything else in the golden is
// a pure function of the injected Now/sources/provider/catalog.
func canonicalSystem() snapshot.SystemInfo {
	return snapshot.SystemInfo{
		OS: "testos", Arch: "testarch", Hostname: "golden-host",
		ToolVersion: "golden", GoVersion: "goX",
	}
}

// goldenAssemble builds the deterministic snapshot the golden captures: a fixed
// clock, absent detection (stub sources), a fixed Claude usage set, an isolated
// (empty) user config dir so no machine-local authored catalog leaks in, and the
// host-variant System block normalized. Two calls must be byte-identical.
func goldenAssemble(t *testing.T) snapshot.Snapshot {
	t.Helper()
	// Isolate usercatalog.Load() (honors XDG_CONFIG_HOME) so the embedded catalog
	// is the only catalog input — no dependence on the developer's machine.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	snap, err := Assemble(context.Background(), Options{
		ToolVersion:   "golden",
		Now:           now,
		Provider:      stubUsageProvider{recs: claudeUsage(now, 1)},
		DetectSources: stubDetectSources(),
	})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	snap.System = canonicalSystem()
	return snap
}

// VAL-SNAPSHOT-001: golden Snapshot.JSON() byte-stability. A snapshot produced by
// engine.Assemble with injected Now/sources/catalog marshals to a byte-exact,
// platform-independent golden, and repeated assembly is byte-identical (the
// determinism proof, robust even if the embedded catalog evolves). The golden
// artifact lives with its owning package (snapshot/testdata/golden), and
// snapshot.TestSnapshotGoldenByteStable proves it is Parse→JSON stable.
func TestAssembleGoldenSnapshot(t *testing.T) {
	first, err := goldenAssemble(t).JSON()
	if err != nil {
		t.Fatal(err)
	}
	// Determinism across full re-assembly (not just re-marshal).
	second, err := goldenAssemble(t).JSON()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("engine.Assemble is not byte-deterministic across identical injected inputs")
	}

	path := filepath.Join("..", "snapshot", "testdata", "golden", "snapshot_v1.golden")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(path, first, 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with UPDATE_GOLDEN=1 to create): %v", err)
	}
	if !bytes.Equal(want, first) {
		t.Errorf("assembled snapshot differs from golden snapshot_v1.golden; if the change is intentional, bump the schema version and regenerate with UPDATE_GOLDEN=1")
	}
}
