// Package usercatalog is the enterprise-independent store for LOCALLY AUTHORED
// recommendations. A dev drafts a full new rec (name, url, use-case, multiplier
// value-or-range, per-harness setup) and it is persisted here — in its OWN file
// under the tool config dir, deliberately separate from catalog.json (the
// power-user manual-override file) and profile.json — then merged into the live
// catalog through the SAME neutral Upsert seam catalog.json uses, so authored
// recs show up in recs/compare/projection with correct compounding and zero
// engine changes (VAL-MENU-REG-001).
//
// Isolating authored recs in their own store, tagging them Source:"authored",
// and merging them through the neutral Upsert seam is the exact shape a future
// enterprise-suggestion feeder can read/emit — the store is independently
// feedable and replaceable.
//
// This is a core engine package (VAL-ARCH-001): it imports only the standard
// library, core safeio, and core registry — never a presentation/TUI or engine
// package. It is modeled on internal/core/profile.
package usercatalog
