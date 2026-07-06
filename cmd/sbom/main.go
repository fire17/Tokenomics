package main

import (
	"flag"
	"fmt"
	"os"

	"tokenomics/internal/supplychain"
)

func main() {
	os.Exit(run())
}

// run holds the real work so deferred cleanup (f.Close) runs before the process
// exits; main() only translates the returned code into os.Exit.
func run() int {
	binary := flag.String("binary", "", "path to the compiled binary to inventory (required)")
	name := flag.String("name", "tokenomicsd", "component name recorded in the SBOM metadata")
	out := flag.String("out", "", "output SBOM path (default: stdout)")
	flag.Parse()

	if *binary == "" {
		fmt.Fprintln(os.Stderr, "sbom: -binary is required")
		return 2
	}
	bi, err := supplychain.ReadBuildInfo(*binary)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sbom: %v\n", err)
		return 1
	}
	w := os.Stdout
	if *out != "" {
		f, err := os.Create(*out)
		if err != nil {
			fmt.Fprintf(os.Stderr, "sbom: %v\n", err)
			return 1
		}
		defer f.Close()
		w = f
	}
	if err := supplychain.WriteSBOM(w, *name, bi); err != nil {
		fmt.Fprintf(os.Stderr, "sbom: %v\n", err)
		return 1
	}
	fmt.Fprintf(os.Stderr, "sbom: %d modules (CGO_ENABLED=%s, trimpath=%v)\n", len(bi.Modules), bi.CGOEnabled, bi.Trimpath)
	return 0
}
