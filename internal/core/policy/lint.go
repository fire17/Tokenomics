package policy

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// Severity classifies a lint Diagnostic. An Error is a schema-invalid condition
// that must fail a `policy lint` (exit 3) and block an `apply`; a Warning is
// surfaced (stderr) but does not, by itself, fail validation.
type Severity string

const (
	// SeverityError is a schema-invalid condition that fails `policy lint` (exit 3)
	// and blocks an `apply`.
	SeverityError Severity = "error"
	// SeverityWarning is surfaced but does not, by itself, fail validation.
	SeverityWarning Severity = "warning"
)

// Diagnostic is one finding from Lint. Code is a stable machine-readable tag;
// ToolID names the offending tool when the finding is tool-scoped (empty for
// document-level findings); Message is a human-readable, secret-free summary.
type Diagnostic struct {
	Severity Severity
	Code     string
	ToolID   string
	Message  string
}

// IsError reports whether the diagnostic is error-severity.
func (d Diagnostic) IsError() bool { return d.Severity == SeverityError }

// HasError reports whether any diagnostic in ds is error-severity. `policy lint`
// exits 3 iff this is true (DESIGN §5.4 / §6).
func HasError(ds []Diagnostic) bool {
	for _, d := range ds {
		if d.IsError() {
			return true
		}
	}
	return false
}

// Lint runs schema-lint plus the vision-required config checks over a policy
// (DESIGN §5.4), returning every finding in a deterministic order. catalogIDs is
// the set of recommendation ids the product catalog recognizes; it is used to
// resolve declared tool ids (an id that resolves against it is "known").
//
// Error-severity findings (a `policy lint` exits 3 on any):
//   - an unsupported `version:` (not in {1,2});
//   - an empty tool id;
//   - a duplicate tool id;
//   - an invalid `state:` (not required/forbidden/optional);
//   - a single id declared both `required` and `forbidden` (collision);
//   - NO tool id resolves against the catalog (every id unknown).
//
// Warning-severity findings (surfaced, non-fatal):
//   - a tool id that does not resolve against the catalog, when at least one
//     other id does resolve (a likely typo, not a broken document);
//   - a `forbidden` tool (enforcement is deferred in Phase-1);
//   - a `pin:` set (the Phase-2 executor is not built — it is a no-op today);
//   - a `locks:` entry whose id is not present in `tools:` (VAL-POLICY-014);
//   - a `non_sensitive_repos` glob that does not compile (VAL-POLICY-015) — a
//     broken whitelist entry can only ever make the classifier MORE sensitive
//     (fail-closed, see SensitivityPolicy.Classify), so it is a warning, not a
//     schema-fatal error.
//
// Lint is a pure function: it never touches the filesystem or network and does
// not mutate its arguments.
func Lint(p Policy, catalogIDs []string) []Diagnostic {
	var diags []Diagnostic

	// --- document-level: schema version ---
	if p.Version != 0 && !isSupportedPolicyVersion(p.Version) {
		diags = append(diags, Diagnostic{
			Severity: SeverityError,
			Code:     "unsupported-version",
			Message:  fmt.Sprintf("unsupported policy version %d (supported: 1, 2)", p.Version),
		})
	}

	catalog := make(map[string]bool, len(catalogIDs))
	for _, id := range catalogIDs {
		catalog[strings.TrimSpace(id)] = true
	}

	// --- per-tool pass: emptiness, duplicates, state validity, pin, catalog ---
	// Group state assignments per id to detect a required/forbidden collision,
	// and count unique known/unknown ids for the catalog-resolution checks.
	seen := map[string]int{}
	statesByID := map[string]map[State]bool{}
	uniqueIDs := []string{} // insertion order preserved for stable output
	uniqueSeen := map[string]bool{}

	for i, t := range p.Tools {
		id := strings.TrimSpace(t.ID)
		if id == "" {
			diags = append(diags, Diagnostic{
				Severity: SeverityError,
				Code:     "empty-id",
				Message:  fmt.Sprintf("tool #%d has an empty id", i+1),
			})
			continue
		}

		seen[id]++
		if seen[id] == 2 { // report a duplicate id exactly once
			diags = append(diags, Diagnostic{
				Severity: SeverityError,
				Code:     "duplicate-id",
				ToolID:   id,
				Message:  fmt.Sprintf("tool id %q appears more than once in tools:", id),
			})
		}
		if !uniqueSeen[id] {
			uniqueSeen[id] = true
			uniqueIDs = append(uniqueIDs, id)
		}

		// State validity is checked against the RAW state (an explicit unknown
		// value is an error); Resolved() is used for the collision analysis.
		if t.State != "" && !isValidState(t.State) {
			diags = append(diags, Diagnostic{
				Severity: SeverityError,
				Code:     "invalid-state",
				ToolID:   id,
				Message:  fmt.Sprintf("tool %q has invalid state %q (want required|forbidden|optional)", id, t.State),
			})
		}

		st := t.Resolved()
		if statesByID[id] == nil {
			statesByID[id] = map[State]bool{}
		}
		statesByID[id][st] = true

		if t.Pin != "" {
			diags = append(diags, Diagnostic{
				Severity: SeverityWarning,
				Code:     "pin-phase2-noop",
				ToolID:   id,
				Message:  fmt.Sprintf("tool %q sets pin %q but Setup execution is a Phase-2 seam (no-op this phase)", id, t.Pin),
			})
		}
	}

	// --- required∧forbidden collision (per id) ---
	collision := []string{}
	for id, set := range statesByID {
		if set[StateRequired] && set[StateForbidden] {
			collision = append(collision, id)
		}
	}
	sort.Strings(collision)
	for _, id := range collision {
		diags = append(diags, Diagnostic{
			Severity: SeverityError,
			Code:     "required-and-forbidden",
			ToolID:   id,
			Message:  fmt.Sprintf("tool %q is declared both required and forbidden", id),
		})
	}

	// --- forbidden enforcement-deferred warning (per unique id, sorted) ---
	forbidden := []string{}
	for _, id := range uniqueIDs {
		if statesByID[id][StateForbidden] {
			forbidden = append(forbidden, id)
		}
	}
	for _, id := range forbidden {
		diags = append(diags, Diagnostic{
			Severity: SeverityWarning,
			Code:     "enforcement-deferred",
			ToolID:   id,
			Message:  fmt.Sprintf("tool %q is forbidden; enforcement (removal) is deferred to a later phase", id),
		})
	}

	// --- catalog resolution: warn on an unknown id when others resolve; error
	//     when NO id resolves (every id unknown). Only meaningful when there is
	//     at least one declared id AND a catalog to resolve against. ---
	if len(uniqueIDs) > 0 && len(catalog) > 0 {
		var resolved int
		unknown := []string{}
		for _, id := range uniqueIDs {
			if catalog[id] {
				resolved++
			} else {
				unknown = append(unknown, id)
			}
		}
		if resolved == 0 {
			diags = append(diags, Diagnostic{
				Severity: SeverityError,
				Code:     "no-catalog-match",
				Message:  "no declared tool id resolves against the recommendation catalog",
			})
		} else {
			for _, id := range unknown {
				diags = append(diags, Diagnostic{
					Severity: SeverityWarning,
					Code:     "unknown-id",
					ToolID:   id,
					Message:  fmt.Sprintf("tool id %q does not resolve against the recommendation catalog (typo?)", id),
				})
			}
		}
	}

	// --- locks: a locked id absent from tools: (warn) ---
	declared := map[string]bool{}
	for _, id := range uniqueIDs {
		declared[id] = true
	}
	for _, lock := range p.Locks {
		id := strings.TrimSpace(lock)
		if id == "" {
			continue
		}
		if !declared[id] {
			diags = append(diags, Diagnostic{
				Severity: SeverityWarning,
				Code:     "lock-absent",
				ToolID:   id,
				Message:  fmt.Sprintf("locked id %q is not declared in tools:", id),
			})
		}
	}

	// --- sensitivity globs must compile ---
	if p.Sensitivity != nil {
		for _, glob := range p.Sensitivity.NonSensitiveRepos {
			g := strings.TrimSpace(glob)
			if g == "" {
				continue
			}
			if _, err := path.Match(g, ""); err != nil {
				diags = append(diags, Diagnostic{
					Severity: SeverityWarning,
					Code:     "invalid-glob",
					Message:  fmt.Sprintf("non_sensitive_repos glob %q does not compile: %v", g, err),
				})
			}
		}
	}

	return diags
}
