// Package engine assembles the single typed Snapshot that every frontend (the
// Charm TUI and the headless JSON entrypoint) consumes (VAL-ARCH-002). It wires
// the core sub-engines — config, providers/registries, detection, economics —
// into one value. This milestone populates system info, the catalog projection,
// real detection (installed harnesses + versions, recommendation-tool presence,
// auth mode, plan/account tier, method-item presence rules), and seam-level
// rating; and ingests real usage into the windows and per-harness token totals.
//
// This is a core engine package (VAL-ARCH-001): it imports config, data,
// detect, providers, registry, economics, and snapshot — all core — and never
// a presentation/TUI package.
package engine
