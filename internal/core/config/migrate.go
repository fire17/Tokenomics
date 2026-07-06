package config

import (
	"encoding/json"
	"log"
	"strconv"
)

// SchemaVersion is the economics-table JSON contract version this build writes
// and fully understands. It mirrors the "schema_version" field in the embedded
// economics.json (Config.SchemaVersion). Bump it — and add a migration case in
// Migrate — only when the on-disk shape changes in a way a reader must act on
// (ADR-M2 forbids a casual bump).
const SchemaVersion = "1"

// Migrate is the single injection point for economics-config schema migrations.
// It inspects a raw economics-config document's declared schema_version and
// returns the bytes the decoder should actually parse, plus whether it rewrote
// them.
//
// Policy today (SchemaVersion is "1", and no migration exists yet):
//
//   - "" or "1" — the document is at the current schema (an empty/absent version
//     is treated as current and stamped to SchemaVersion at decode time). No-op:
//     the bytes are returned unchanged.
//   - a KNOWN older version — run that version's forward migration. None exist
//     yet; the version switch below is exactly where a future vN→vN+1 step is
//     added (oldest-first), so every load flows through one migration path.
//   - a NEWER / unrecognized version — forward-tolerance (mirrors the log+ack
//     discipline in internal/core/msg): the bytes are returned UNCHANGED so the
//     lenient decode keeps every field this build DOES understand, and a clear
//     warning is logged. The document is NEVER discarded or replaced by the
//     embedded defaults.
//   - garbage that is not even a JSON object with a string schema_version — not
//     decided here: it falls through to the normal decode, which returns the
//     existing malformed-document error. A malformed file must surface as an
//     error, never be silently swapped for defaults (that is the caller's cue to
//     preserve the user's file, not overwrite it).
//
// # ADR — the migration seam (why this is thin, not a library of migrations)
//
// SchemaVersion is "1" and there is no migration to run, so this is deliberately
// a pass-through today. The point of landing the seam now is that the day a
// field's meaning changes, the migration hooks HERE — a case in the version
// switch, on the one path every load funnels through — with the forward-
// tolerance and never-discard guarantees already pinned by tests. This read/
// migrate/stamp path transforms bytes IN MEMORY ONLY and never rewrites the
// user's file on disk, so it needs no backup. A future migration that must
// REWRITE the on-disk file MUST first write a sibling "<name>.pre-migrate.bak"
// via the safeio idioms before overwriting, so a botched migration can never
// destroy the user's original data.
func Migrate(raw []byte) (out []byte, changed bool, err error) {
	ver, ok := probeSchemaVersion(raw)
	if !ok {
		// Not a JSON object carrying a string schema_version (garbage, a bare
		// array/null, or a legacy/model-less doc): nothing to migrate. Hand the
		// bytes to the decoder unchanged; genuinely malformed input then surfaces
		// the normal parse error rather than being turned into a silent default.
		return raw, false, nil
	}
	switch ver {
	case "", SchemaVersion:
		// Current schema. No structural migration; the decoder stamps an empty
		// version to SchemaVersion in memory.
		return raw, false, nil
	// FUTURE MIGRATIONS HOOK HERE, oldest-first, e.g.:
	//   case "1":
	//       out, err = migrateV1toV2(raw) // must .pre-migrate.bak before any disk rewrite
	//       return out, err == nil, err
	default:
		// A version this build does not recognize. Forward-tolerance: preserve
		// the file, warn, and let the lenient decode keep every field this build
		// understands. Never discard, never replace with embedded defaults.
		if schemaIsNewer(ver, SchemaVersion) {
			log.Printf("config: economics.json has a newer schema_version %q (this build understands %q); using it as-is — settings this build does not recognize are ignored and the file is left untouched", ver, SchemaVersion)
		} else {
			log.Printf("config: economics.json has an unrecognized schema_version %q (this build understands %q); using it as-is without migration", ver, SchemaVersion)
		}
		return raw, false, nil
	}
}

// probeSchemaVersion cheaply extracts the declared schema_version from a raw
// document without committing to the full Config shape. ok is false when the
// bytes are not a decodable JSON object or carry no schema_version field — in
// which case there is nothing to migrate and the normal decode takes over. A
// pointer target distinguishes an absent field from an explicit empty string;
// both are treated as "current" downstream.
func probeSchemaVersion(raw []byte) (version string, ok bool) {
	var probe struct {
		SchemaVersion *string `json:"schema_version"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return "", false
	}
	if probe.SchemaVersion == nil {
		return "", false
	}
	return *probe.SchemaVersion, true
}

// schemaIsNewer reports whether numeric version ver is strictly greater than
// current. Non-numeric versions are not "newer" (they are unrecognized), so the
// warning wording stays honest.
func schemaIsNewer(ver, current string) bool {
	v, err1 := strconv.Atoi(ver)
	c, err2 := strconv.Atoi(current)
	if err1 != nil || err2 != nil {
		return false
	}
	return v > c
}
