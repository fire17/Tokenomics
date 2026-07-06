package supplychain_test

import (
	"os/exec"
	"strings"
	"testing"

	"tokenomics/internal/supplychain"
)

// goListModules runs `go list -m all` and returns the sorted "module version"
// lines (excluding the main module, the first line).
func goListModules(t *testing.T) []string {
	t.Helper()
	out, err := exec.Command("go", "list", "-m", "all").Output()
	if err != nil {
		t.Fatalf("go list -m all: %v", err)
	}
	var mods []string
	for i, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if i == 0 || line == "" { // line 0 is the main module (tokenomics)
			continue
		}
		mods = append(mods, line)
	}
	return mods
}

// TestDependencyAllowlist proves the module set is bounded by the committed
// allowlist: a NEW module (a would-be fourth spine dep, or any unreviewed
// transitive addition) fails the check because it is absent from allowlist.txt
// (VAL-SEC-012). It also flags a stale allowlist entry so the file stays honest.
func TestDependencyAllowlist(t *testing.T) {
	if testing.Short() {
		t.Skip("exec: runs the go toolchain")
	}
	allow := supplychain.AllowlistSet()
	current := goListModules(t)

	var introduced []string
	for _, m := range current {
		if !allow[m] {
			introduced = append(introduced, m)
		}
	}
	if len(introduced) > 0 {
		t.Fatalf("modules present but NOT on the committed allowlist (a new/unreviewed dependency — "+
			"run `make dep-allowlist-update` if intentional):\n  %s", strings.Join(introduced, "\n  "))
	}

	// Reverse direction: a committed allowlist entry that no longer resolves means
	// the file drifted stale (also a review signal, not a silent pass).
	curSet := make(map[string]bool, len(current))
	for _, m := range current {
		curSet[m] = true
	}
	var stale []string
	for m := range allow {
		if !curSet[m] {
			stale = append(stale, m)
		}
	}
	if len(stale) > 0 {
		t.Fatalf("allowlist entries no longer in `go list -m all` (regenerate allowlist.txt):\n  %s",
			strings.Join(stale, "\n  "))
	}
}

// TestSpineDepsPresentAndCapped asserts the three (and only three) spine-added
// third-party modules are present and pinned, capping the spine's supply-chain
// surface (VAL-SEC-012, DESIGN §22).
func TestSpineDepsPresentAndCapped(t *testing.T) {
	if testing.Short() {
		t.Skip("exec: runs the go toolchain")
	}
	if len(supplychain.SpineDeps) > 3 {
		t.Fatalf("spine third-party deps capped at three, got %d: %v", len(supplychain.SpineDeps), supplychain.SpineDeps)
	}
	paths := make(map[string]bool)
	for _, m := range goListModules(t) {
		paths[supplychain.ModulePath(m)] = true
	}
	for _, dep := range supplychain.SpineDeps {
		if !paths[dep] {
			t.Fatalf("declared spine dep %q is not in the module graph", dep)
		}
	}
}

// TestGoModVerify asserts every module checksum verifies (pinned + tamper-evident
// go.sum, VAL-SEC-012).
func TestGoModVerify(t *testing.T) {
	if testing.Short() {
		t.Skip("exec: runs the go toolchain")
	}
	out, err := exec.Command("go", "mod", "verify").CombinedOutput()
	if err != nil {
		t.Fatalf("go mod verify failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "all modules verified") {
		t.Fatalf("go mod verify unexpected output: %s", out)
	}
}
