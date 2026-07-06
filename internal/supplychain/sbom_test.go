package supplychain_test

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"sort"
	"testing"

	"tokenomics/internal/supplychain"
)

// buildDaemon builds the tokenomicsd binary pure-Go (CGO_ENABLED=0 -trimpath) so
// the SBOM/build-info assertions run against the REAL compiled artifact, not
// source.
func buildDaemon(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("exec: builds the tokenomicsd binary")
	}
	bin := filepath.Join(t.TempDir(), "tokenomicsd")
	cmd := exec.Command("go", "build", "-trimpath", "-o", bin, "../../cmd/tokenomicsd")
	cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build tokenomicsd: %v\n%s", err, out)
	}
	return bin
}

// TestSBOMMatchesBinaryModules proves the emitted SBOM's component set is exactly
// the module set compiled into the tokenomicsd binary — no phantom or missing
// components (VAL-SEC-014). It also confirms the build is pure-Go + trimpath
// (VAL-SEC-013), since both facts come from the same `go version -m` read of the
// real artifact.
func TestSBOMMatchesBinaryModules(t *testing.T) {
	bin := buildDaemon(t)

	bi, err := supplychain.ReadBuildInfo(bin)
	if err != nil {
		t.Fatalf("read build info: %v", err)
	}
	// VAL-SEC-013 corroboration: the artifact really is a pure-Go trimpath build.
	if bi.CGOEnabled != "0" {
		t.Fatalf("CGO_ENABLED = %q, want 0 (pure-Go build)", bi.CGOEnabled)
	}
	if !bi.Trimpath {
		t.Fatal("trimpath not set on the built binary")
	}
	if len(bi.Modules) == 0 {
		t.Fatal("binary reports zero embedded modules")
	}

	// Generate the SBOM the release pipeline ships.
	var buf bytes.Buffer
	if err := supplychain.WriteSBOM(&buf, "tokenomicsd", bi); err != nil {
		t.Fatalf("write sbom: %v", err)
	}
	var doc struct {
		BOMFormat  string `json:"bomFormat"`
		Components []struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"components"`
	}
	if err := json.Unmarshal(buf.Bytes(), &doc); err != nil {
		t.Fatalf("sbom is not valid JSON: %v", err)
	}
	if doc.BOMFormat != "CycloneDX" {
		t.Fatalf("bomFormat = %q, want CycloneDX", doc.BOMFormat)
	}

	// The SBOM component set must equal the binary's embedded module set.
	want := make([]string, 0, len(bi.Modules))
	for _, m := range bi.Modules {
		want = append(want, m.Path+"@"+m.Version)
	}
	got := make([]string, 0, len(doc.Components))
	for _, c := range doc.Components {
		got = append(got, c.Name+"@"+c.Version)
	}
	sort.Strings(want)
	sort.Strings(got)
	if len(got) != len(want) {
		t.Fatalf("sbom has %d components, binary has %d modules", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sbom/binary module mismatch at %d: sbom=%q binary=%q", i, got[i], want[i])
		}
	}

	// No phantom modules: every SBOM component resolves in the module graph
	// (`go list -m all`), i.e. the SBOM is a subset of the honest dependency set.
	graph := make(map[string]bool)
	for _, line := range goListModules(t) {
		graph[supplychain.ModulePath(line)] = true
	}
	for _, c := range doc.Components {
		if !graph[c.Name] {
			t.Fatalf("sbom component %q is not in `go list -m all` (phantom module)", c.Name)
		}
	}
}
