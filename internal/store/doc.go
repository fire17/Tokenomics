// Package store is the central control-plane persistence abstraction the /v1
// HTTP routes mount on: configs, assignments, per-dev state, version inventory,
// skill roster/content, suggestions, the four-eyes approval queue, releases, and
// report history.
//
// The design (docs/design/spine/DESIGN.md §5) names ONE Store interface with a
// sqliteStore now and a pgstore >5k-device seam. This package ships that
// interface plus an in-memory implementation (Memory) that is the substrate the
// server binary and its tests run against. A real SQLite/Postgres backend is a
// drop-in behind the same interface (SEAM-STORE) — no handler change.
//
// Boundaries: this package imports only the standard library and the stdlib-only
// core leaves (registry, wire). It never imports a presentation/TUI package
// (VAL-ARCH-001) and never performs HTTP concerns — routing, auth, and status
// codes live in internal/server.
package store
