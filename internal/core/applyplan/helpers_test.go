package applyplan

import (
	"path/filepath"
	"testing"

	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/snapshot"
	"tokenomics/internal/core/testutil/goldentest"
)

// entry is a compact catalog-entry spec for building deterministic fixtures.
type entry struct {
	id       string
	present  bool
	mult     float64
	incompat []string
	setup    map[string]snapshot.HarnessSetup
}

// mkSnap builds a snapshot whose Catalog is exactly the given entries, in order.
// Every other snapshot field stays zero — the reconcile engine reads only the
// catalog (id/present/multiplier/incompatibilities/setup) and the System block
// (echoed into the report host), so a minimal snapshot is a faithful fixture.
func mkSnap(entries ...entry) snapshot.Snapshot {
	var snap snapshot.Snapshot
	snap.System.Hostname = "test-host"
	snap.System.OS = "testos"
	snap.System.Arch = "testarch"
	snap.System.ToolVersion = "test"
	for _, e := range entries {
		snap.Catalog = append(snap.Catalog, snapshot.CatalogEntry{
			ID:                  e.id,
			Title:               "Title-" + e.id,
			Category:            "cat",
			Present:             e.present,
			EffectiveMultiplier: e.mult,
			IncompatibleWith:    e.incompat,
			Setup:               e.setup,
		})
	}
	return snap
}

// tool is a compact policy-tool spec.
type tool struct {
	id    string
	state policy.State
	note  string
}

// mkPolicy builds a v2 policy with the given rev and tools.
func mkPolicy(rev string, tools ...tool) policy.Policy {
	p := policy.Policy{Version: 2, Rev: rev}
	for _, t := range tools {
		p.Tools = append(p.Tools, policy.ToolPolicy{ID: t.id, State: t.state, Note: t.note})
	}
	return p
}

// goldenPath returns the testdata path for a golden file.
func goldenPath(name string) string { return filepath.Join("testdata", name) }

// checkGolden compares got against the golden file through the single repo
// helper (VAL-GOLDEN-001). These plan/reconcile goldens predate the
// testdata/golden layout, so they are compared in place via AssertFile.
func checkGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	goldentest.AssertFile(t, got, goldenPath(name))
}
