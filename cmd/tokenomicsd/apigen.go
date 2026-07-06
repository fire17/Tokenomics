//go:build ignore
// +build ignore

package main

// apigen is the `go generate` driver that regenerates web/src/api.gen.ts from
// the committed OpenAPI snapshot. The actual generation logic lives in the
// compiled, unit-tested package cmd/tokenomicsd/spagen (VAL-SPA-006), so the
// checked-in api.gen.ts is provably GenerateAPITypes(parse(openapi.snapshot.json)).

import (
	"fmt"
	"os"
	"path/filepath"

	"tokenomics/cmd/tokenomicsd/spagen"
)

func main() {
	repoRoot := findRepoRoot()
	if repoRoot == "" {
		fmt.Fprintf(os.Stderr, "cannot find repo root\n")
		os.Exit(1)
	}

	snapshotPath := filepath.Join(repoRoot, "cmd/tokenomicsd/openapi.snapshot.json")
	data, err := os.ReadFile(snapshotPath)
	if err != nil {
		// Fail loud: the snapshot is the single source. No silent empty fallback —
		// that is exactly what let the old generator emit a hardcoded literal.
		fmt.Fprintf(os.Stderr, "read openapi snapshot %s: %v\n", snapshotPath, err)
		fmt.Fprintf(os.Stderr, "  (run `UPDATE_GOLDEN=1 go test ./cmd/tokenomicsd/ -run OpenAPISnapshot` to reconcile it first)\n")
		os.Exit(1)
	}

	doc, err := spagen.ParseSnapshot(data)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}

	typesCode, err := spagen.GenerateAPITypes(doc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "generate api types: %v\n", err)
		os.Exit(1)
	}

	outFile := filepath.Join(repoRoot, "web/src/api.gen.ts")
	if err := os.WriteFile(outFile, []byte(typesCode), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write api types: %v\n", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "Generated %s from %s\n", outFile, snapshotPath)
}

func findRepoRoot() string {
	candidates := []string{".", "..", "../..", "../../.."}
	for _, c := range candidates {
		if _, err := os.Stat(filepath.Join(c, "go.mod")); err == nil {
			return c
		}
	}
	return ""
}
