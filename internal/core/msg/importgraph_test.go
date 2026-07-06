package msg

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// repoRoot locates the module root from this source file's position.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate source tree")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", ".."))
}

// TestImportGraph_StdlibSafeioRegistryOnly pins VAL-MSG-016: the import
// closure of internal/core/msg is a subset of {standard library,
// internal/core/safeio, internal/core/registry} — never net, crypto, a
// spine/transport package, internal/tui, or social (mirrors-not-imports,
// ADR-20/P22). The closure is enumerated with `go list -deps`; any
// module-owned package outside the allowlist, any external module, and any
// direct net/crypto import fails the test.
func TestImportGraph_StdlibSafeioRegistryOnly(t *testing.T) {
	root := repoRoot(t)

	// 1. Full closure: tokenomics-owned deps must be exactly the allowlist;
	// no external (dotted-first-segment) module may appear at all. Stdlib
	// packages (first path segment without a dot, e.g. "encoding/json",
	// including stdlib-internal crypto seeding the runtime pulls) are the
	// only other members.
	cmd := exec.Command("go", "list", "-deps", "./internal/core/msg")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -deps in %s: %v", root, err)
	}
	allowedOwned := map[string]bool{
		"tokenomics/internal/core/msg":      true,
		"tokenomics/internal/core/safeio":   true,
		"tokenomics/internal/core/registry": true,
	}
	var closure []string
	for _, dep := range strings.Fields(string(out)) {
		closure = append(closure, dep)
		first, _, _ := strings.Cut(dep, "/")
		switch {
		case dep == "tokenomics" || strings.HasPrefix(dep, "tokenomics/"):
			if !allowedOwned[dep] {
				t.Errorf("closure contains module package %q outside {msg, safeio, registry} (VAL-MSG-016)", dep)
			}
		case strings.Contains(first, "."):
			t.Errorf("closure contains external module %q — core/msg must be dependency-free (CH4/P22)", dep)
		}
		// The transport/presentation bans by name, wherever they might hide.
		for _, banned := range []string{"internal/tui", "social", "internal/wire", "charm.land", "bubbletea", "lipgloss"} {
			if strings.Contains(dep, banned) {
				t.Errorf("closure contains banned package %q (matched %q)", dep, banned)
			}
		}
	}
	if len(closure) == 0 {
		t.Fatal("go list returned an empty closure")
	}

	// 2. Direct imports of the three owned packages: never net/* or crypto/*
	// (the stdlib closure may contain runtime-internal crypto seeding, so the
	// no-net/no-crypto rule is enforced where it means something: on the
	// imports our own code declares). registry's long-standing net/url use
	// (URL field validation) is the single allowed exception — parsing only,
	// no sockets.
	for pkg, allowed := range map[string]map[string]bool{
		"tokenomics/internal/core/msg":      {},
		"tokenomics/internal/core/safeio":   {},
		"tokenomics/internal/core/registry": {"net/url": true},
	} {
		cmd := exec.Command("go", "list", "-f", `{{join .Imports "\n"}}`, pkg)
		cmd.Dir = root
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go list imports of %s: %v", pkg, err)
		}
		for _, imp := range strings.Fields(string(out)) {
			if allowed[imp] {
				continue
			}
			if imp == "net" || strings.HasPrefix(imp, "net/") {
				t.Errorf("%s directly imports %q — net is banned in core/msg's closure (VAL-MSG-016)", pkg, imp)
			}
			if imp == "crypto" || strings.HasPrefix(imp, "crypto/") {
				t.Errorf("%s directly imports %q — crypto is banned in core/msg's closure (VAL-MSG-016)", pkg, imp)
			}
		}
	}
}
