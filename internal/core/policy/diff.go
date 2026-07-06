package policy

import "sort"

// PolicyDiff op labels. Colorblind-safe rendering (icon + label + hue, never
// red/green alone) is the SPA's job (VAL-CONFIG-010); the server names the op
// semantically only. Op strings are a stable, additive vocabulary — a consumer
// that meets an unknown op logs and skips it (P20, VAL-CONFIG-011).
const (
	DiffOpAdded   = "added"
	DiffOpRemoved = "removed"
	DiffOpChanged = "changed"
)

// PolicyDiff group kinds. "rec" groups per-recommendation changes; "section"
// groups top-level settings (organization/rev/sensitivity). Additive vocabulary
// — an unknown kind is skipped by the renderer (VAL-CONFIG-011).
const (
	DiffKindRec     = "rec"
	DiffKindSection = "section"
)

// PolicyDiffEntry is one change within a group: an op, the stable id of the
// changed thing (a rec id, or a settings field key), a human label, and the
// before/after values for a `changed` op. It carries NO secret — organization
// text is the admin's responsibility (documented in the policy sample) and rec
// ids/states are non-sensitive.
type PolicyDiffEntry struct {
	Op    string `json:"op"`
	ID    string `json:"id"`
	Label string `json:"label"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
}

// PolicyDiffGroup groups related entries by rec or section so the SPA renders a
// structured tree, never a text diff (VAL-CONFIG-010).
type PolicyDiffGroup struct {
	Kind    string            `json:"kind"`
	Title   string            `json:"title"`
	Entries []PolicyDiffEntry `json:"entries"`
}

// PolicyDiff is the server-authored structured diff between a base and a desired
// policy — the payload the config-editor preview renders (VAL-CONFIG-010). It is
// grouped by rec/section (added/removed/changed) and never re-diffed client-side
// (P0/P12). Groups is always non-nil (empty array, never null) so a strict array
// consumer never chokes.
type PolicyDiff struct {
	Groups []PolicyDiffGroup `json:"groups"`
}

// Diff computes the structured difference from base to desired. Both policies
// are normalized first (v1 desired→v2 state migration, Resolved() states) so the
// diff compares apples to apples regardless of which schema version authored
// them. It is a pure function: deterministic, order-independent (entries sorted
// by id), no I/O.
//
// The "rec" group holds one entry per tool id present in either policy: a tool
// only in desired is `added`, only in base is `removed`, and a tool in both whose
// resolved State or Note changed is `changed` (from→to). The "section" group holds
// top-level settings changes (organization, rev, and whether the sensitivity
// classifier is enabled). Unchanged fields produce no entry.
func Diff(base, desired Policy) PolicyDiff {
	nb, nd := base.Normalize(), desired.Normalize()

	baseByID := map[string]ToolPolicy{}
	for _, t := range nb.Tools {
		baseByID[t.ID] = t
	}
	desByID := map[string]ToolPolicy{}
	for _, t := range nd.Tools {
		desByID[t.ID] = t
	}

	// Union of ids, sorted for deterministic output.
	idset := map[string]bool{}
	for id := range baseByID {
		idset[id] = true
	}
	for id := range desByID {
		idset[id] = true
	}
	ids := make([]string, 0, len(idset))
	for id := range idset {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	recEntries := make([]PolicyDiffEntry, 0, len(ids))
	for _, id := range ids {
		b, inBase := baseByID[id]
		d, inDes := desByID[id]
		switch {
		case !inBase && inDes:
			recEntries = append(recEntries, PolicyDiffEntry{
				Op: DiffOpAdded, ID: id, Label: id, To: string(d.State),
			})
		case inBase && !inDes:
			recEntries = append(recEntries, PolicyDiffEntry{
				Op: DiffOpRemoved, ID: id, Label: id, From: string(b.State),
			})
		default: // in both
			if b.State != d.State || b.Note != d.Note {
				recEntries = append(recEntries, PolicyDiffEntry{
					Op: DiffOpChanged, ID: id, Label: id,
					From: string(b.State), To: string(d.State),
				})
			}
		}
	}

	groups := []PolicyDiffGroup{}
	if len(recEntries) > 0 {
		groups = append(groups, PolicyDiffGroup{
			Kind: DiffKindRec, Title: "Recommendations", Entries: recEntries,
		})
	}

	if sec := sectionDiff(nb, nd); len(sec) > 0 {
		groups = append(groups, PolicyDiffGroup{
			Kind: DiffKindSection, Title: "Settings", Entries: sec,
		})
	}

	return PolicyDiff{Groups: groups}
}

// sectionDiff diffs the top-level (non-tool) settings: organization, rev, and
// whether the sensitivity classifier is enabled. Each produces at most one
// `changed`/`added`/`removed` entry.
func sectionDiff(base, desired Policy) []PolicyDiffEntry {
	var out []PolicyDiffEntry
	out = appendScalarDiff(out, "organization", "Organization", base.Organization, desired.Organization)
	out = appendScalarDiff(out, "rev", "Revision", base.Rev, desired.Rev)

	baseSens := base.Sensitivity != nil
	desSens := desired.Sensitivity != nil
	if baseSens != desSens {
		e := PolicyDiffEntry{ID: "sensitivity", Label: "Sensitivity classifier"}
		switch {
		case !baseSens && desSens:
			e.Op, e.To = DiffOpAdded, "enabled"
		case baseSens && !desSens:
			e.Op, e.From = DiffOpRemoved, "enabled"
		}
		out = append(out, e)
	}
	return out
}

// appendScalarDiff appends a `changed`/`added`/`removed` entry when a scalar
// string field moved. Empty→value is `added`, value→empty is `removed`,
// value→other is `changed`.
func appendScalarDiff(out []PolicyDiffEntry, id, label, from, to string) []PolicyDiffEntry {
	if from == to {
		return out
	}
	e := PolicyDiffEntry{ID: id, Label: label, From: from, To: to}
	switch {
	case from == "":
		e.Op, e.From = DiffOpAdded, ""
	case to == "":
		e.Op, e.To = DiffOpRemoved, ""
	default:
		e.Op = DiffOpChanged
	}
	out = append(out, e)
	return out
}
