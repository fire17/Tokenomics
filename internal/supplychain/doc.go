// Package supplychain pins the module dependency discipline (P22, VAL-SEC-012):
// the set of modules compiled into the product is bounded by a committed
// allowlist, and the spine's own third-party additions are exactly three
// ({gopkg.in/yaml.v3, golang.org/x/crypto, modernc.org/sqlite}). The allowlist is
// checked in CI so a fourth third-party module cannot slip in unreviewed, and it
// backs the SBOM (VAL-SEC-014).
//
// allowlist.txt is the committed `go list -m all` snapshot (one "module version"
// per line, sorted). Regenerate it deliberately (make dep-allowlist-update) when a
// dependency legitimately changes; a drift is a review signal, not a silent pass.
package supplychain
