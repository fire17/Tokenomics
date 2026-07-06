package supplychain

import (
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strings"
)

// Module is one component of the Software Bill of Materials: a module path, its
// version, and (when available) its go.sum hash.
type Module struct {
	Path    string `json:"path"`
	Version string `json:"version"`
	Sum     string `json:"sum,omitempty"`
}

// BuildInfo captures the reproducible-build-relevant settings baked into a Go
// binary (VAL-SEC-013): whether cgo was enabled and the trimpath flag.
type BuildInfo struct {
	Modules    []Module
	CGOEnabled string // "0" for a pure-Go build
	Trimpath   bool
	GoVersion  string
}

// ReadBuildInfo parses `go version -m <binary>`: the embedded module list and the
// build settings. It is how the SBOM (VAL-SEC-014) and the pure-Go assertion
// (VAL-SEC-013) are derived from the actual compiled artifact, not from source.
func ReadBuildInfo(binaryPath string) (BuildInfo, error) {
	out, err := exec.Command("go", "version", "-m", binaryPath).Output()
	if err != nil {
		return BuildInfo{}, fmt.Errorf("go version -m %s: %w", binaryPath, err)
	}
	return parseBuildInfo(string(out)), nil
}

func parseBuildInfo(s string) BuildInfo {
	var bi BuildInfo
	for _, line := range strings.Split(s, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "dep", "=>":
			// dep <path> <version> [<sum>]
			if len(fields) >= 3 {
				m := Module{Path: fields[1], Version: fields[2]}
				if len(fields) >= 4 {
					m.Sum = fields[3]
				}
				bi.Modules = append(bi.Modules, m)
			}
		case "build":
			if len(fields) >= 2 {
				kv := strings.SplitN(fields[1], "=", 2)
				if len(kv) == 2 {
					switch kv[0] {
					case "CGO_ENABLED":
						bi.CGOEnabled = kv[1]
					case "-trimpath":
						bi.Trimpath = kv[1] == "true"
					}
				}
			}
		default:
			// "<binary>: go1.26.1" — capture the go version token.
			for _, f := range fields {
				if strings.HasPrefix(f, "go1.") {
					bi.GoVersion = f
				}
			}
		}
	}
	sort.Slice(bi.Modules, func(i, j int) bool { return bi.Modules[i].Path < bi.Modules[j].Path })
	return bi
}

// cycloneDX is a minimal CycloneDX-1.5-shaped SBOM document.
type cycloneDX struct {
	BOMFormat   string         `json:"bomFormat"`
	SpecVersion string         `json:"specVersion"`
	Version     int            `json:"version"`
	Components  []cdxComponent `json:"components"`
	Metadata    cdxMeta        `json:"metadata"`
}

type cdxMeta struct {
	Component cdxComponent `json:"component"`
}

type cdxComponent struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Version string `json:"version"`
	PURL    string `json:"purl,omitempty"`
}

// WriteSBOM emits a CycloneDX JSON SBOM for the binary's module set to w
// (VAL-SEC-014). The component set matches the modules compiled into the binary.
func WriteSBOM(w io.Writer, binaryName string, bi BuildInfo) error {
	doc := cycloneDX{
		BOMFormat:   "CycloneDX",
		SpecVersion: "1.5",
		Version:     1,
		Metadata: cdxMeta{Component: cdxComponent{
			Type: "application", Name: binaryName, Version: bi.GoVersion,
		}},
	}
	for _, m := range bi.Modules {
		doc.Components = append(doc.Components, cdxComponent{
			Type:    "library",
			Name:    m.Path,
			Version: m.Version,
			PURL:    "pkg:golang/" + m.Path + "@" + m.Version,
		})
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}
