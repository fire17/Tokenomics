package engine

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	"tokenomics/internal/core/snapshot"
	"tokenomics/internal/core/testutil/goldentest"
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

	// The golden is OWNED by the snapshot package (leaf, no engine import) but
	// PRODUCED here by engine.Assemble — routed through the single repo helper
	// (VAL-GOLDEN-001/003) via its explicit cross-package path.
	path := filepath.Join("..", "snapshot", "testdata", "golden", "snapshot_v1.golden")
	goldentest.AssertFile(t, first, path)
}
