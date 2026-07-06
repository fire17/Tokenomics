package applyplan

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// VAL-RECONCILE-004: applyplan is an engine-free leaf — its non-test source
// imports only internal/core/policy, internal/core/snapshot, and stdlib; never
// engine or tui. This scans the package's own import statements (the same edge
// `go list -deps ./internal/core/applyplan` reports) so the boundary is enforced
// in-repo, not just by an external command.
func TestImportGraph_EngineAndTUIFree(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	allowedInternal := map[string]bool{
		"tokenomics/internal/core/policy":   true,
		"tokenomics/internal/core/snapshot": true,
	}
	sawSource := false
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue // test files may import engine/detect to PROVE behavior
		}
		sawSource = true
		af, err := parser.ParseFile(fset, f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		for _, imp := range af.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if strings.Contains(path, "internal/core/engine") {
				t.Errorf("%s imports engine (%s) — applyplan must be engine-free (VAL-RECONCILE-004)", f, path)
			}
			if strings.Contains(path, "internal/tui") {
				t.Errorf("%s imports tui (%s) — core leaf must be presentation-free", f, path)
			}
			// Any tokenomics/internal import must be on the allowlist.
			if strings.HasPrefix(path, "tokenomics/internal/") && !allowedInternal[path] {
				t.Errorf("%s imports disallowed internal package %s (allowed: policy, snapshot)", f, path)
			}
		}
	}
	if !sawSource {
		t.Fatal("no non-test source files scanned")
	}
}
