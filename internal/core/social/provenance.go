package social

import (
	"encoding/json"
	"sort"
	"time"
)

// ProvenanceRow is one imports.json audit entry (VAL-IMPORT-011): which rec was
// imported, from whom, in which bundle, when, and how (add/overwrite/rename).
type ProvenanceRow struct {
	RecID     string    `json:"rec_id"`
	FromDevID string    `json:"from_dev_id"`
	BundleID  string    `json:"bundle_id"`
	At        time.Time `json:"at"`
	Action    string    `json:"action"`
}

// ImportsTable is the imports.json provenance side-table. It is the provenance
// SOURCE OF TRUTH because imported recs stay Source="authored" in the catalog
// (the usercatalog.AddImported preserve-Source capability is a filed NEEDS-CORE
// seam T5 does NOT build — VAL-IMPORT-020). The table is RETENTION-BOUNDED
// (VAL-IMPORT-022).
type ImportsTable struct {
	SchemaVersion string          `json:"schema_version"`
	Rows          []ProvenanceRow `json:"rows"`
}

// Append adds rows then prunes to the retention bound (the NEWER of N entries /
// D days — whichever prunes first), oldest-first, on EVERY write
// (VAL-IMPORT-022). now is injected for deterministic tests. A row with a zero At
// is stamped to now: imports.json is an audit of WHEN I imported, so a share that
// carried no (server-authoritative) timestamp still records a meaningful,
// retention-correct import time instead of an ancient zero-time row that the
// prune below would drop the instant it was written (VAL-IMPORT-011/022).
func (t *ImportsTable) Append(rows []ProvenanceRow, cfg Config, now time.Time) {
	if t.SchemaVersion == "" {
		t.SchemaVersion = SchemaVersion
	}
	for i := range rows {
		if rows[i].At.IsZero() {
			rows[i].At = now
		}
	}
	t.Rows = append(t.Rows, rows...)
	t.prune(cfg, now)
}

func (t *ImportsTable) prune(cfg Config, now time.Time) {
	maxN := cfg.ImportRetentionEntries
	maxD := cfg.ImportRetentionDays
	if maxN <= 0 {
		maxN = DefaultConfig().ImportRetentionEntries
	}
	if maxD <= 0 {
		maxD = DefaultConfig().ImportRetentionDays
	}
	// Drop rows older than maxD days.
	cutoff := now.AddDate(0, 0, -maxD)
	kept := make([]ProvenanceRow, 0, len(t.Rows))
	for _, r := range t.Rows {
		if !r.At.Before(cutoff) {
			kept = append(kept, r)
		}
	}
	// Then cap to the NEWEST maxN by At.
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].At.Before(kept[j].At) })
	if len(kept) > maxN {
		kept = kept[len(kept)-maxN:]
	}
	t.Rows = kept
}

// Marshal is the disk round-trip write (the DI layer owns the file path under the
// tool config dir; social never writes outside it).
func (t ImportsTable) Marshal() ([]byte, error) { return json.MarshalIndent(t, "", "  ") }

// ParseImportsTable decodes the side-table; empty/missing yields a fresh table.
func ParseImportsTable(data []byte) (ImportsTable, error) {
	t := ImportsTable{SchemaVersion: SchemaVersion}
	if len(data) == 0 {
		return t, nil
	}
	if err := json.Unmarshal(data, &t); err != nil {
		return ImportsTable{}, err
	}
	return t, nil
}
