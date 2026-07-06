// Package recoverride is the presentation-free store for MANUAL recommendation-
// status overrides — the user taking "complete control" of a rec's state
// (not-installed / available / active) independent of what detection found.
//
// It is deliberately its OWN file under the tool config dir (rec_overrides.json),
// separate from rec_order.json (display order), catalog.json (power-user manual
// catalog edits), authored-recs.json (locally authored recs) and profile.json, so
// a user's status decisions stay isolated and independently replaceable. An
// override is provenance-carrying (Source, SetAt) so a later feeder — or an audit —
// can tell WHO set a state and WHEN.
//
// The store NEVER destroys detection truth. It records only the user's chosen
// status per rec; the merge layer (merge.go) combines it with the detected status
// to produce an EFFECTIVE status plus an origin, and clearing an override reverts a
// rec to exactly what detection reports. That keeps green detection-DRIVEN
// (VAL-MENU-GREEN-001): a user-set state is rendered as a distinct-but-close shade,
// never as a forged detection.
//
// This is a core engine package (VAL-ARCH-001): it imports only the standard
// library and core safeio — never a presentation/TUI or engine package. It is
// modeled on internal/core/usercatalog and internal/core/profile. Writes go only
// through safeio into the tool config dir (AGENTS.md hard rule #2).
package recoverride
