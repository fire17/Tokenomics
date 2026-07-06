package social

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/usercatalog"
)

// ItemClass is the import classification of one incoming rec (VAL-IMPORT-001):
// exactly one of the five.
type ItemClass string

// The five import classifications (VAL-IMPORT-001), one per incoming rec.
const (
	ClassNew              ItemClass = "new"               // absent from BOTH live catalog and authored store — clean import
	ClassCollisionMine    ItemClass = "collision_mine"    // id present in my authored store
	ClassCollisionShipped ItemClass = "collision_shipped" // id is a Reserved shipped rec
	ClassIdentical        ItemClass = "identical"         // same id AND equal sha256 — converging no-op
	ClassInvalid          ItemClass = "invalid"           // failed ingest-side Validate
)

// Resolution is the per-item action the importer will take. CollisionMine
// defaults to "skip" so an import never causes silent data loss (VAL-IMPORT-002);
// CollisionShipped allows only skip|rename (VAL-IMPORT-003); New defaults to
// "add".
type Resolution struct {
	Action string // "add" | "skip" | "overwrite" | "rename"
	NewID  string // rename target (pre-slugify)
}

// FieldDiff is one changed field surfaced for a CollisionMine (VAL-IMPORT-002).
type FieldDiff struct {
	Field  string
	Mine   string
	Theirs string
}

// ImportItem is one classified incoming rec plus its diff / resolution / review.
type ImportItem struct {
	Rec        registry.Recommendation
	Class      ItemClass
	Diff       []FieldDiff
	Resolution Resolution
	Warnings   []string
	Err        error
}

// Importable reports whether the item can be applied — everything but Invalid,
// subject to its Resolution.
func (it ImportItem) Importable() bool { return it.Class != ClassInvalid }

// ImportPlan is the classified bundle (VAL-IMPORT-001).
type ImportPlan struct {
	Items []ImportItem
}

// recHash is the sha256 of the rec's canonical JSON — the identity used to detect
// a converging no-op (VAL-IMPORT-004). registry.Recommendation marshals
// deterministically (fixed struct field order), so json.Marshal IS canonical for
// the equal-content check. Source is normalized OUT before hashing: it is
// provenance metadata, not rec CONTENT, and a stored rec is always
// Source="authored" while an inbound share may carry an empty/foreign Source — so
// two recs with identical content are "already have" regardless of Source. This
// is what makes a genuine round-trip re-import converge idempotently (the stored
// catalog's authored recs match the freshly-ingested clamped form — VAL-IMPORT-004).
func recHash(r registry.Recommendation) string {
	r.Source = "" // content-only identity; provenance lives in imports.json (VAL-IMPORT-011)
	b, _ := json.Marshal(r)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// BuildPlan classifies every incoming rec into EXACTLY ONE ItemClass against the
// live reserved set and my authored store (VAL-IMPORT-001). NormalizeAuthored +
// Validate run AT INGEST (defense-in-depth — VAL-IMPORT-017) and each imported
// rec's Confidence is EXPLICITLY clamped to "low" regardless of the sender's
// value (VAL-IMPORT-013, since NormalizeAuthored only fills an EMPTY confidence).
// A nil reserved guard is SAFE — the shipped-collision check is skipped while
// own-store collision still applies (VAL-IMPORT-003).
func BuildPlan(set ShareSet, reserved func(id string) bool, store usercatalog.Store, cfg Config) ImportPlan {
	byID := make(map[string]registry.Recommendation, len(store.Recommendations))
	for _, r := range store.Recommendations {
		byID[r.ID] = r
	}
	plan := ImportPlan{Items: make([]ImportItem, 0, len(set.Recs))}
	for _, in := range set.Recs {
		plan.Items = append(plan.Items, classify(in, reserved, byID, cfg))
	}
	return plan
}

func classify(in registry.Recommendation, reserved func(string) bool, mine map[string]registry.Recommendation, cfg Config) ImportItem {
	in.NormalizeAuthored()
	in.Confidence = "low" // VAL-IMPORT-013: clamp regardless of sender value (hostile "high" is lowered)
	if err := in.Validate(); err != nil {
		return ImportItem{Rec: in, Class: ClassInvalid, Err: err} // per-item skip, valid items still import (VAL-IMPORT-005)
	}
	it := ImportItem{Rec: in, Warnings: plausibilityWarnings(in, cfg)}

	if cur, ok := mine[in.ID]; ok {
		if recHash(cur) == recHash(in) {
			it.Class = ClassIdentical // converging no-op (VAL-IMPORT-004)
			return it
		}
		it.Class = ClassCollisionMine
		it.Diff = diffRecs(cur, in)
		it.Resolution = Resolution{Action: "skip"} // default skip — no silent data loss
		return it
	}
	if reserved != nil && reserved(in.ID) {
		it.Class = ClassCollisionShipped
		it.Resolution = Resolution{Action: "skip"} // only skip|rename permitted (VAL-IMPORT-003)
		return it
	}
	it.Class = ClassNew
	it.Resolution = Resolution{Action: "add"}
	return it
}

// plausibilityWarnings emits a review WARNING (not a reject) when a rec exceeds
// the config-backed plausibility ceiling (VAL-IMPORT-015). The rec remains
// importable.
func plausibilityWarnings(r registry.Recommendation, cfg Config) []string {
	ceil := cfg.PlausibilityCeiling
	if ceil <= 0 {
		ceil = DefaultConfig().PlausibilityCeiling
	}
	var w []string
	if r.EffectiveMult() > ceil {
		w = append(w, fmt.Sprintf("implausible-multiplier: x%.3g exceeds ceiling x%.3g", r.EffectiveMult(), ceil))
	}
	return w
}

// diffRecs surfaces the field-level diff for a CollisionMine (VAL-IMPORT-002):
// title / multiplier / band / URL / setup.
func diffRecs(mine, theirs registry.Recommendation) []FieldDiff {
	var d []FieldDiff
	add := func(field, a, b string) {
		if a != b {
			d = append(d, FieldDiff{Field: field, Mine: a, Theirs: b})
		}
	}
	add("title", mine.Title, theirs.Title)
	add("multiplier", fmt.Sprintf("%.3g", mine.EffectiveMult()), fmt.Sprintf("%.3g", theirs.EffectiveMult()))
	add("band", fmt.Sprintf("%.3g-%.3g", mine.MultiplierMin, mine.MultiplierMax), fmt.Sprintf("%.3g-%.3g", theirs.MultiplierMin, theirs.MultiplierMax))
	add("url", mine.URL, theirs.URL)
	add("setup", fmt.Sprintf("%d-harness", len(mine.Setup)), fmt.Sprintf("%d-harness", len(theirs.Setup)))
	return d
}
