// Command sbom emits a CycloneDX SBOM for a compiled Go binary (VAL-SEC-014). It
// reads the module set baked into the binary via `go version -m` and writes a
// CycloneDX JSON document whose component set matches those modules — the
// supply-chain integrity artifact attached to a release (DESIGN §8).
//
//	go run ./cmd/sbom -binary dist/tokenomicsd -name tokenomicsd -out dist/sbom.json
package main
