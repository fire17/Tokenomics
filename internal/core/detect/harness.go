package detect

import (
	"context"
	"regexp"
)

// HarnessSpec describes how to detect one AI harness: the binary to resolve on
// PATH and the arguments that make it print its version. Detection is a pure
// function of the spec + Sources, so adding a harness (opencode, aider, gemini,
// ...) is just another spec — the extensibility HARNESS-001 requires.
type HarnessSpec struct {
	ID          string
	DisplayName string
	Binary      string
	VersionArgs []string
}

// HarnessResult is one harness's detection outcome. Absent harnesses are
// reported with Present=false (never an error), so a missing tool degrades
// gracefully instead of crashing.
type HarnessResult struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Present bool   `json:"present"`
	Path    string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
}

// DefaultHarnessSpecs are the harnesses this mission targets: Claude Code and
// Codex. The list is the extension point — appending a spec adds a harness
// without touching the detection logic.
func DefaultHarnessSpecs() []HarnessSpec {
	return []HarnessSpec{
		{ID: "claude", DisplayName: "Claude Code", Binary: "claude", VersionArgs: []string{"--version"}},
		{ID: "codex", DisplayName: "Codex", Binary: "codex", VersionArgs: []string{"--version"}},
	}
}

// SpecForID returns the detection spec for a harness ID. Known harnesses get an
// explicit spec; any other ID gets a sensible default (binary == ID, probed
// with `--version`) so a harness registered elsewhere is still detectable
// without editing this table.
func SpecForID(id, displayName string) HarnessSpec {
	for _, s := range DefaultHarnessSpecs() {
		if s.ID == id {
			return s
		}
	}
	name := displayName
	if name == "" {
		name = id
	}
	return HarnessSpec{ID: id, DisplayName: name, Binary: id, VersionArgs: []string{"--version"}}
}

// Harnesses detects every spec against srcs, returning one result each in the
// input order.
func Harnesses(ctx context.Context, srcs Sources, specs []HarnessSpec) []HarnessResult {
	out := make([]HarnessResult, 0, len(specs))
	for _, spec := range specs {
		out = append(out, DetectHarness(ctx, srcs, spec))
	}
	return out
}

// DetectHarness detects a single harness. It resolves the binary on PATH; if
// absent it reports Present=false. If present it best-effort reads the version
// via the spec's version args — a version-probe failure still yields
// Present=true (the binary exists) with an empty Version rather than an error.
func DetectHarness(ctx context.Context, srcs Sources, spec HarnessSpec) HarnessResult {
	res := HarnessResult{ID: spec.ID, Name: spec.DisplayName}
	if res.Name == "" {
		res.Name = spec.ID
	}
	if srcs.LookPath == nil {
		return res // no way to look up → treat as absent, never panic
	}
	path, found := srcs.LookPath(spec.Binary)
	if !found {
		return res // absent → Present stays false
	}
	res.Present = true
	res.Path = path
	if srcs.Run != nil {
		if out, err := srcs.Run(ctx, path, spec.VersionArgs...); err == nil {
			res.Version = ParseVersion(out)
		}
	}
	return res
}

// versionRe matches a dotted version core with an optional prerelease/build
// suffix, e.g. "2.1.197" or "0.129.0-alpha.15". It intentionally accepts the
// two- and three-segment forms harnesses print.
var versionRe = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?(?:[-.][0-9A-Za-z][0-9A-Za-z.-]*)?`)

// ParseVersion extracts the version token from a harness's `--version` output.
// It returns the first version-shaped substring, so it tolerates prefixes and
// suffixes like "2.1.197 (Claude Code)" or "codex-cli 0.129.0-alpha.15". When
// no version is found it returns "".
func ParseVersion(out string) string {
	return versionRe.FindString(out)
}
