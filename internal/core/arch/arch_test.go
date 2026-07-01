package arch

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// forbidden lists substrings that must never appear in any core import path.
// These are the presentation/TUI dependencies (Charm v2 + banner) and the
// frontend package itself. A match means a core package imports presentation,
// which violates VAL-ARCH-001.
var forbidden = []string{
	"bubbletea",
	"lipgloss",
	"bubbles",
	"/huh",
	"glamour",
	"go-figure",
	"tokenomics/internal/tui",
}

// coreDir returns the absolute path to internal/core, derived from this test
// file's own location so the check is independent of the working directory.
func coreDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve test file path")
	}
	// thisFile = .../internal/core/arch/arch_test.go → up two = internal/core.
	return filepath.Dir(filepath.Dir(thisFile))
}

// VAL-ARCH-001: zero core→presentation import edges.
func TestCoreHasNoPresentationImports(t *testing.T) {
	root := coreDir(t)
	fset := token.NewFileSet()
	scanned := 0

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		f, perr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if perr != nil {
			return perr
		}
		scanned++
		for _, imp := range f.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			for _, bad := range forbidden {
				if strings.Contains(p, bad) {
					rel, _ := filepath.Rel(root, path)
					t.Errorf("core file %s imports presentation package %q (VAL-ARCH-001 violation)", rel, p)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking core tree: %v", err)
	}
	if scanned == 0 {
		t.Fatal("scanned no core Go files — check coreDir resolution")
	}
	t.Logf("scanned %d core Go files under %s; zero presentation imports", scanned, root)
}
