package policy

import (
	"os/exec"
	"strings"
	"testing"
)

// VAL-POLICY-025: internal/core/policy is a leaf — its full transitive
// dependency set contains none of applyplan, engine, or tui (nor any
// presentation library), preserving the cycle-safe boundary (applyplan imports
// policy one-way, never the reverse). Proven by `go list -deps` on the package.
func TestPolicy_IsLeaf(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skipf("go toolchain not on PATH: %v", err)
	}
	cmd := exec.Command("go", "list", "-deps", ".")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps .: %v\n%s", err, out)
	}
	deps := strings.Split(strings.TrimSpace(string(out)), "\n")

	forbidden := []string{
		"tokenomics/internal/core/applyplan",
		"tokenomics/internal/core/engine",
		"tokenomics/internal/tui",
		"tokenomics/internal/wire",
		// presentation libraries (defense in depth)
		"bubbletea", "lipgloss", "bubbles", "/huh", "glamour", "go-figure",
	}
	for _, dep := range deps {
		dep = strings.TrimSpace(dep)
		for _, bad := range forbidden {
			if strings.Contains(dep, bad) {
				t.Errorf("policy must not depend on %q (matched forbidden %q) — leaf boundary violated", dep, bad)
			}
		}
	}

	// Sanity: the allowed core dependency (snapshot) IS present, proving the
	// scan actually resolved the real dependency graph.
	joined := strings.Join(deps, "\n")
	if !strings.Contains(joined, "tokenomics/internal/core/snapshot") {
		t.Errorf("expected snapshot in the dependency set; go list output:\n%s", joined)
	}
}
