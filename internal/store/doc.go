// Package store is the central control-plane persistence abstraction the /v1
// HTTP routes mount on: configs, assignments, per-dev state, version inventory,
// skill roster/content, suggestions, the four-eyes approval queue, releases, and
// report history.
//
// The design (docs/design/spine/DESIGN.md §5) names ONE Store interface with a
// sqliteStore now and a pgstore >5k-device seam. This package ships that
// interface plus an in-memory implementation (Memory) that is the substrate the
// server binary and its tests run against; sqlstore.go is the durable SQLite
// SEAM-STORE backend (admin tables + the fleet snapshot row) that survives a
// server restart, and a Postgres backend remains a drop-in behind the same
// interfaces — no handler change. The AdminStore (admin identity, audit,
// break-glass; admin.go) also lives here since the revamp-A1 verdict-B
// relayering; internal/server keeps aliases.
//
// Boundaries: this package imports the standard library, the stdlib-only core
// leaves (registry, wire, safeio), the pure-Go SQLite driver, and x/crypto
// (argon2 break-glass hashing). It never imports a presentation/TUI package
// (VAL-ARCH-001) and never performs HTTP concerns — routing, auth policy, and
// status codes live in internal/server.
package store
