// Package arch documents and enforces the core→presentation boundary
// (VAL-ARCH-001): the core engine never imports a presentation/TUI/frontend
// package. The enforcement lives in arch_test.go, which parses the imports of
// every package under internal/core and fails if any references a presentation
// dependency. Presentation (internal/tui) and the entrypoint (cmd/tokenomics)
// depend on the core — never the reverse.
package arch
