// Package snapshot defines the single typed, JSON-serializable value that the
// Tokenomics core engine emits and that every frontend (the Charm TUI, the
// headless JSON entrypoint, and any future frontend candidate) consumes.
//
// This package is the core→frontend contract (VAL-ARCH-002). It is a leaf
// package: it imports only the standard library and MUST NOT import any
// presentation/TUI package (VAL-ARCH-001). The JSON shape produced here is the
// stable contract a non-Go frontend (Node+Ink, Python+Textual, ...) would read
// (VAL-ARCH-003).
package snapshot
