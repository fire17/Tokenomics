// Package providers holds the concrete harness/data provider stubs and the
// default recommendation catalog, and wires them into fresh registries.
//
// Stubs implement the registry interfaces so the open-closed seam is real
// (VAL-ARCH-004); the actual detection/parsing logic lands in later
// milestones. Adding a harness, data source, or recommendation here does not
// require editing any other provider.
//
// This is a core engine package (VAL-ARCH-001): it imports only the standard
// library and the core registry package, never a presentation/TUI package.
package providers
