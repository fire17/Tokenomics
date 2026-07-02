package wire

import (
	"os/exec"
	"strings"
	"testing"
)

// TestWireImportGraph (VAL-WIRE-001): enumerate wire's FULL transitive import set
// via `go list -deps` and assert it is a subset of {stdlib, internal/core/registry}.
// A check-in adding a core/msg, core/policy, core/engine, or any other internal
// or third-party import fails this test. This is the depguard arch rule; because
// the transitive set is proven ⊆ {stdlib, registry}, wire also builds on an
// isolated snapshot that contains only wire + registry + the stdlib (the
// "isolated module snapshot compiles" clause of VAL-WIRE-001).
func TestWireImportGraph(t *testing.T) {
	const self = "tokenomics/internal/wire"
	const allowedInternal = "tokenomics/internal/core/registry"

	out, err := exec.Command("go", "list", "-deps", self).CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps %s: %v\n%s", self, err, out)
	}

	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		dep := strings.TrimSpace(line)
		if dep == "" {
			continue
		}
		switch {
		case dep == self, dep == allowedInternal:
			// wire itself and the one allowed mirror-source dependency.
			continue
		case strings.HasPrefix(dep, "tokenomics/"):
			t.Errorf("wire imports disallowed internal package %q (only %q is allowed)", dep, allowedInternal)
		case isStdlib(dep):
			// standard library — always allowed.
			continue
		default:
			t.Errorf("wire imports disallowed external package %q (stdlib + registry only)", dep)
		}
	}
}

// isStdlib reports whether an import path is a Go standard-library package. Stdlib
// paths have no dot in their first path segment (e.g. "encoding/json",
// "crypto/ed25519", "unsafe"); everything module-scoped has a dotted domain
// (e.g. "tokenomics/...", "charm.land/...", "gopkg.in/...", "aead.dev/...").
func isStdlib(pkg string) bool {
	first := pkg
	if i := strings.IndexByte(pkg, '/'); i >= 0 {
		first = pkg[:i]
	}
	return !strings.Contains(first, ".")
}
