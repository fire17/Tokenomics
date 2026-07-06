package supplychain

import (
	_ "embed"
	"sort"
	"strings"
)

//go:embed allowlist.txt
var allowlistRaw string

// SpineDeps is the exhaustive set of third-party modules the spine is allowed to
// add on top of the pre-existing product (TUI) dependency baseline (DESIGN §22).
// The list is capped at three by policy; a fourth entry here is a deliberate,
// reviewed change, never an accident.
var SpineDeps = []string{
	"golang.org/x/crypto",
	"gopkg.in/yaml.v3",
	"modernc.org/sqlite",
}

// Allowlist returns the committed set of "module version" lines.
func Allowlist() []string {
	var out []string
	for _, line := range strings.Split(allowlistRaw, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	sort.Strings(out)
	return out
}

// AllowlistSet returns the allowlist as a lookup set keyed by "module version".
func AllowlistSet() map[string]bool {
	set := make(map[string]bool)
	for _, l := range Allowlist() {
		set[l] = true
	}
	return set
}

// ModulePath returns the module path from a "module version" line (the token
// before the first space), or the whole line when unversioned.
func ModulePath(line string) string {
	if i := strings.IndexByte(line, ' '); i >= 0 {
		return line[:i]
	}
	return line
}
