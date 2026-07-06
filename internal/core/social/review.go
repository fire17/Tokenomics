package social

import (
	"fmt"

	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/usercatalog"
)

// This file is the RECIPIENT REVIEW surface: an inbound share is presented for a
// human/CLI decision with HONEST attribution (the sender's numbers are always a
// CLAIM, never our measured truth) and a preview of what accepting would do to
// the downstream compounding multiplier (×A→×B) BEFORE any store mutation. It is
// pure, stdlib+registry only, and never mutates.

// ReviewLine renders the attribution-as-CLAIM one-liner for one imported rec
// (assignment: "Peer X claims ×2.3" — never silent). The sender's effective
// multiplier is ALWAYS framed as THEIR claim, and the ingest-clamped
// Confidence="low" (VAL-IMPORT-013) is shown so the reviewer weighs it as
// unverified — an import can never present a peer's optimistic number as fact.
// from is the ADVISORY display dev id (Provenance.FromDevID, VAL-SOC-016); an
// empty id renders as "a peer" rather than a silent blank.
func ReviewLine(rec registry.Recommendation, from string) string {
	who := from
	if who == "" {
		who = "a peer"
	}
	conf := rec.Confidence
	if conf == "" {
		conf = "low"
	}
	return fmt.Sprintf("Peer %s claims ×%.3g (confidence %s, unverified)", who, rec.EffectiveMult(), conf)
}

// Projection is the preview-before-accept of the downstream compounding
// multiplier a review would move to if the imported rec were accepted: ×A (the
// reviewer's CURRENT authored catalog, compounded) → ×B (that product with the
// imported rec's CLAIMED factor folded in). It is a PREVIEW, not a promise —
// Factor is the sender's claim (surfaced by ReviewLine, warned by
// plausibilityWarnings at the ceiling), never our measured value.
type Projection struct {
	Current   float64 // ×A — product of the current authored catalog's effective multipliers (≥1)
	Factor    float64 // the imported rec's CLAIMED effective multiplier
	Projected float64 // ×B — Current × Factor
}

// compoundCatalog is the compounding product of every rec's effective multiplier
// (empty catalog → 1.0). It mirrors economics.Multiplier's product-of-a-set
// semantics without importing it (social stays a leaf), so the preview speaks
// the same math the engine's bottom-line multiplier uses.
func compoundCatalog(recs []registry.Recommendation) float64 {
	p := 1.0
	for _, r := range recs {
		p *= r.EffectiveMult()
	}
	return p
}

// ProjectImport builds the ×A→×B preview for accepting rec on top of the given
// current authored store. It never reads or writes disk and never mutates the
// store — a review is side-effect-free (the accept is a separate, explicit Apply).
func ProjectImport(rec registry.Recommendation, current usercatalog.Store) Projection {
	a := compoundCatalog(current.Recommendations)
	f := rec.EffectiveMult()
	return Projection{Current: a, Factor: f, Projected: a * f}
}
