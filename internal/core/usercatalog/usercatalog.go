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

import (
	"encoding/json"
	"fmt"

	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/safeio"
)

// SchemaVersion identifies the authored-recs store contract version.
const SchemaVersion = "1"

// FileName is the store's fixed name inside the tool config dir. It is a
// DEDICATED file — not catalog.json, not profile.json — so authored recs stay
// isolated, enterprise-independent, and independently feedable/replaceable.
const FileName = "authored-recs.json"

// Reserved, when set, is consulted by Add to reject an ID that collides with a
// SEEDED/shipped recommendation so authoring can't silently shadow one. It is
// injected (providers sets it in init) so this package stays a pure core package
// with no import of the catalog defaults — dependency inversion, no import cycle.
// nil means "no reserved IDs" (e.g. under a hermetic unit test).
var Reserved func(id string) bool

// Store is the versioned envelope persisted to disk: a schema version plus the
// authored recommendations. Each element is a full registry.Recommendation (the
// same JSON shape catalog.json uses), so the merge path reuses the existing
// unmarshal/Upsert with no new mapping.
type Store struct {
	SchemaVersion   string                    `json:"schema_version"`
	Recommendations []registry.Recommendation `json:"recommendations"`
}

// Path returns the store's absolute path inside the tool config dir
// (~/.config/tokenomics/authored-recs.json, honoring $XDG_CONFIG_HOME). It does
// not create anything; it errors only if the config dir cannot be resolved.
func Path() (string, error) {
	return safeio.ConfigPath(FileName)
}

// Load reads and decodes the authored-recs store. A missing file returns an
// empty store (never an error) — the same first-run tolerance as profile/catalog.
func Load() (Store, error) {
	path, err := Path()
	if err != nil {
		return Store{SchemaVersion: SchemaVersion}, err
	}
	data, err := safeio.ReadFile(path)
	if err != nil {
		// Missing file is the common first-run case: return an empty store.
		return Store{SchemaVersion: SchemaVersion}, nil
	}
	var s Store
	if err := json.Unmarshal(data, &s); err != nil {
		return Store{SchemaVersion: SchemaVersion}, fmt.Errorf("usercatalog: parse %s: %w", path, err)
	}
	if s.SchemaVersion == "" {
		s.SchemaVersion = SchemaVersion
	}
	return s, nil
}

// index returns the position of id in the store, or -1.
func (s Store) index(id string) int {
	for i := range s.Recommendations {
		if s.Recommendations[i].ID == id {
			return i
		}
	}
	return -1
}

// DEFERRED SEAM — imported-rec provenance preservation (RES-19b, VAL-CORE-006).
// Add and Upsert below intentionally hard-set rec.Source = "authored", DISCARDING
// any imported Source a caller supplies. Preserving an imported provenance is an
// explicitly deferred, non-v1-blocking core seam: the deferred fix is a dedicated
// AddImported(rec, source) entrypoint (or making Add/Upsert preserve a non-empty
// rec.Source). Until it lands, social's imports.json side-table is the provenance
// source of truth, so v1 ships unblocked. This comment NAMES the seam so the
// deferral is auditable (grep AddImported) and is NOT silently half-built —
// TestUserCatalogSourceToday pins the current "always authored" behavior.

// Add inserts rec as a NEW authored recommendation. It normalizes authored
// defaults, validates (the cheap gate before any write), then errors if the ID
// collides with a seeded/shipped rec (Reserved) or with a rec already in the
// store — so Add can never silently shadow a shipped rec or overwrite your own
// (use Upsert to edit your own).
func (s *Store) Add(rec registry.Recommendation) error {
	rec.Source = "authored" // DEFERRED SEAM (VAL-CORE-006): imported Source discarded; see AddImported note above
	rec.NormalizeAuthored()
	if err := rec.Validate(); err != nil {
		return err
	}
	if Reserved != nil && Reserved(rec.ID) {
		return fmt.Errorf("usercatalog: id %q collides with a shipped recommendation (choose a different name)", rec.ID)
	}
	if s.index(rec.ID) >= 0 {
		return fmt.Errorf("usercatalog: recommendation %q already authored (use Upsert to edit it)", rec.ID)
	}
	s.Recommendations = append(s.Recommendations, rec)
	return nil
}

// Upsert inserts rec, or replaces an existing authored rec with the same ID. It
// normalizes + validates first. Unlike Add it allows editing your own authored
// rec, but it still refuses to shadow a seeded/shipped rec.
func (s *Store) Upsert(rec registry.Recommendation) error {
	rec.Source = "authored" // DEFERRED SEAM (VAL-CORE-006): imported Source discarded; see AddImported note above Add
	rec.NormalizeAuthored()
	if err := rec.Validate(); err != nil {
		return err
	}
	if Reserved != nil && Reserved(rec.ID) {
		return fmt.Errorf("usercatalog: id %q collides with a shipped recommendation (choose a different name)", rec.ID)
	}
	if i := s.index(rec.ID); i >= 0 {
		s.Recommendations[i] = rec
		return nil
	}
	s.Recommendations = append(s.Recommendations, rec)
	return nil
}

// Remove deletes the authored rec with the given ID. Removing an absent ID is a
// no-op (idempotent).
func (s *Store) Remove(id string) {
	if i := s.index(id); i >= 0 {
		s.Recommendations = append(s.Recommendations[:i], s.Recommendations[i+1:]...)
	}
}

// Save writes the store to the tool config dir as pretty JSON (0600), durably
// (atomic temp+rename so a crash mid-write never corrupts it), and returns the
// absolute path written. The write is confined to the config dir by safeio, so
// authoring can never write into ~/.claude or ~/.codex (AGENTS.md hard rule #1).
func Save(s Store) (string, error) {
	if s.SchemaVersion == "" {
		s.SchemaVersion = SchemaVersion
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return "", fmt.Errorf("usercatalog: encode: %w", err)
	}
	return safeio.WriteConfigFileAtomic(FileName, data, 0o600)
}
