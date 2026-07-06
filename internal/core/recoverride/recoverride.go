package recoverride

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"tokenomics/internal/core/safeio"
)

// SchemaVersion identifies the override-store contract version.
const SchemaVersion = "1"

// FileName is the store's fixed name inside the tool config dir. It is a DEDICATED
// file so status overrides stay isolated and independently feedable/replaceable.
const FileName = "rec_overrides.json"

// The three user-selectable statuses. They mirror the three-state rec dot the TUI
// renders (not installed / available-inactive / active) so a headless `recs set`
// and an interactive cycle drive the SAME state.
const (
	StatusNotInstalled = "not-installed"
	StatusAvailable    = "available"
	StatusActive       = "active"
)

// SourceUser marks an override as user-authored. It is a field (not a constant
// baked into every write) so a future non-user feeder can record its own source
// through the same shape.
const SourceUser = "user"

// ValidStatus reports whether s is one of the three storable statuses.
func ValidStatus(s string) bool {
	switch s {
	case StatusNotInstalled, StatusAvailable, StatusActive:
		return true
	default:
		return false
	}
}

// Override is one user decision about a rec's status: the chosen Status, its
// provenance Source, and the RFC3339 instant it was Set. It is the persisted unit
// and the shape the merge layer consults.
type Override struct {
	Status string `json:"status"`
	Source string `json:"source"`
	SetAt  string `json:"set_at"`
}

// Store is the versioned envelope persisted to disk: a schema version plus the
// per-rec overrides keyed by rec ID. A map keeps lookups O(1) and clearing an
// override a simple delete; JSON map-key order is deterministic (encoding/json
// sorts string keys) so the file stays byte-stable across saves.
type Store struct {
	SchemaVersion string              `json:"schema_version"`
	Overrides     map[string]Override `json:"overrides"`
}

// Path returns the store's absolute path inside the tool config dir
// (~/.config/tokenomics/rec_overrides.json, honoring $XDG_CONFIG_HOME). It does not
// create anything; it errors only if the config dir cannot be resolved.
func Path() (string, error) {
	return safeio.ConfigPath(FileName)
}

// Load reads and decodes the override store. A missing file returns an empty store
// (never an error) — the same first-run tolerance as profile/usercatalog.
func Load() (Store, error) {
	path, err := Path()
	if err != nil {
		return Store{SchemaVersion: SchemaVersion, Overrides: map[string]Override{}}, err
	}
	data, err := safeio.ReadFile(path)
	if err != nil {
		return Store{SchemaVersion: SchemaVersion, Overrides: map[string]Override{}}, nil
	}
	var s Store
	if err := json.Unmarshal(data, &s); err != nil {
		return Store{SchemaVersion: SchemaVersion, Overrides: map[string]Override{}}, fmt.Errorf("recoverride: parse %s: %w", path, err)
	}
	if s.SchemaVersion == "" {
		s.SchemaVersion = SchemaVersion
	}
	if s.Overrides == nil {
		s.Overrides = map[string]Override{}
	}
	return s, nil
}

// Get returns the override for id and whether one is set.
func (s Store) Get(id string) (Override, bool) {
	if s.Overrides == nil {
		return Override{}, false
	}
	o, ok := s.Overrides[id]
	return o, ok
}

// Set records a user status override for id. It validates the status (the cheap
// gate before any write), stamps Source=user and SetAt=now (RFC3339, UTC), and
// replaces any prior override for that id. now is injected so tests are
// deterministic; pass time.Now for production.
func (s *Store) Set(id, status string, now time.Time) error {
	if id == "" {
		return fmt.Errorf("recoverride: empty rec id")
	}
	if !ValidStatus(status) {
		return fmt.Errorf("recoverride: invalid status %q (want %s|%s|%s)", status, StatusNotInstalled, StatusAvailable, StatusActive)
	}
	if s.Overrides == nil {
		s.Overrides = map[string]Override{}
	}
	s.Overrides[id] = Override{Status: status, Source: SourceUser, SetAt: now.UTC().Format(time.RFC3339)}
	return nil
}

// Clear removes id's override, reverting the rec to its detected status. Clearing
// an absent id is a no-op (idempotent). It reports whether anything was removed.
func (s *Store) Clear(id string) bool {
	if s.Overrides == nil {
		return false
	}
	if _, ok := s.Overrides[id]; !ok {
		return false
	}
	delete(s.Overrides, id)
	return true
}

// IDs returns the overridden rec IDs in sorted order — a stable iteration order for
// listing/printing that does not depend on Go's randomized map ranging.
func (s Store) IDs() []string {
	ids := make([]string, 0, len(s.Overrides))
	for id := range s.Overrides {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Save writes the store to the tool config dir as pretty JSON (0600), durably
// (atomic temp+rename), and returns the absolute path written. safeio confines the
// write to the config dir so overrides can never escape into ~/.claude or ~/.codex
// (AGENTS.md hard rule #2).
func Save(s Store) (string, error) {
	if s.SchemaVersion == "" {
		s.SchemaVersion = SchemaVersion
	}
	if s.Overrides == nil {
		s.Overrides = map[string]Override{}
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return "", fmt.Errorf("recoverride: encode: %w", err)
	}
	return safeio.WriteConfigFileAtomic(FileName, data, 0o600)
}
