// Package registry defines the open-closed seams of the Tokenomics core
// engine: harness providers, data providers, and the recommendation catalog
// are all interface/registry based (VAL-ARCH-004). A new harness, data source,
// or recommendation is added by registering an implementation or data row —
// without editing any existing provider.
//
// This is a core engine package (VAL-ARCH-001): it imports only the standard
// library and never a presentation/TUI package.
package registry
