package social

import (
	"fmt"

	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/usercatalog"
)

// Selection resolves WHICH classified items to apply (VAL-IMPORT-006/007): All
// imports every non-invalid item (the ALL path); Only limits to the listed ids;
// Skip excludes the listed ids (the SOME path). Only/Skip are honored only when
// All is false; Only takes precedence over Skip.
type Selection struct {
	All  bool
	Only map[string]bool
	Skip map[string]bool
}

func (sel Selection) selected(id string) bool {
	if sel.All {
		return true
	}
	if len(sel.Only) > 0 {
		return sel.Only[id]
	}
	if sel.Skip[id] {
		return false
	}
	return true
}

// ApplyResult reports what an Apply did (for the CLI transcript + provenance).
type ApplyResult struct {
	Imported []ProvenanceRow
	Skipped  []string
	Invalid  []string
}

// Apply builds the new authored store IN MEMORY from the plan under the given
// selection + resolutions, then performs EXACTLY ONE usercatalog.Save via the
// injected save func (temp+rename, 0600 — file-level all-or-nothing). A Save
// failure imports nothing, preserves the selection, and is retryable
// (VAL-IMPORT-009). It reuses usercatalog Add/Upsert/Reserved VERBATIM — no
// parallel store or collision logic (VAL-IMPORT-010). Imported recs keep
// Source="authored" (VAL-IMPORT-011, via Add/Upsert) and their Setup scripts are
// stored as DATA — this path NEVER executes them (VAL-IMPORT-016; there is no
// os/exec in the package). save==nil defaults to usercatalog.Save.
func Apply(plan ImportPlan, store usercatalog.Store, sel Selection, prov Provenance, save func(usercatalog.Store) (string, error)) (ApplyResult, error) {
	if save == nil {
		save = usercatalog.Save
	}
	// Deep-copy the recommendations slice so building the new store never mutates
	// the caller's in-memory store (all-or-nothing at the disk layer too).
	next := store
	next.Recommendations = append([]registry.Recommendation(nil), store.Recommendations...)

	var res ApplyResult
	for _, it := range plan.Items {
		if it.Class == ClassInvalid {
			res.Invalid = append(res.Invalid, it.Rec.ID)
			continue
		}
		if !sel.selected(it.Rec.ID) {
			res.Skipped = append(res.Skipped, it.Rec.ID)
			continue
		}
		rec := it.Rec
		switch it.Class {
		case ClassIdentical:
			res.Skipped = append(res.Skipped, rec.ID) // converging no-op (VAL-IMPORT-004)
			continue
		case ClassCollisionMine:
			switch it.Resolution.Action {
			case "overwrite":
				if err := next.Upsert(rec); err != nil {
					return ApplyResult{}, err
				}
			case "rename":
				renamed, err := renameRec(rec, it.Resolution.NewID)
				if err != nil {
					return ApplyResult{}, err
				}
				rec = renamed
				if err := next.Add(rec); err != nil { // re-runs the collision guard on the new id (VAL-IMPORT-008)
					return ApplyResult{}, err
				}
			default: // skip
				res.Skipped = append(res.Skipped, rec.ID)
				continue
			}
		case ClassCollisionShipped:
			if it.Resolution.Action != "rename" {
				res.Skipped = append(res.Skipped, rec.ID)
				continue
			}
			renamed, err := renameRec(rec, it.Resolution.NewID)
			if err != nil {
				return ApplyResult{}, err
			}
			rec = renamed
			if err := next.Add(rec); err != nil {
				return ApplyResult{}, err
			}
		default: // ClassNew
			if err := next.Add(rec); err != nil {
				return ApplyResult{}, err
			}
		}
		res.Imported = append(res.Imported, ProvenanceRow{
			RecID:     rec.ID,
			FromDevID: prov.FromDevID,
			BundleID:  prov.BundleID,
			Action:    it.Resolution.Action,
			At:        prov.SharedAt,
		})
	}

	// Exactly ONE Save (VAL-IMPORT-009). An injected Save error imports nothing.
	if _, err := save(next); err != nil {
		return ApplyResult{}, fmt.Errorf("social: import save failed (nothing imported): %w", err)
	}
	return res, nil
}

// renameRec resolves an ID collision by deriving a fresh slug via
// registry.Slugify, then re-validating (loop-safe — VAL-IMPORT-008). The caller
// re-runs Add so the collision guard fires again on the new id.
func renameRec(rec registry.Recommendation, newID string) (registry.Recommendation, error) {
	slug := registry.Slugify(newID)
	if slug == "" {
		return rec, fmt.Errorf("social: rename target %q slugifies to empty", newID)
	}
	rec.ID = slug
	rec.NormalizeAuthored()
	if err := rec.Validate(); err != nil {
		return rec, err
	}
	return rec, nil
}
