package collide

import (
	"sort"

	"tokenomics/internal/core/detect"
	"tokenomics/internal/core/install"
	"tokenomics/internal/core/snapshot"
)

// RecsFromCatalog builds the engine's view of every rec in a catalog, and is the
// GENERAL+DYNAMIC mechanism the P2b-2 done-means asks for: it needs no per-rec
// hand-maintained collision list.
//
// For each rec it takes the SHARPEST evidence available:
//
//	declared — a P2a install.InstallSpec's Effects, when the rec has an authored spec
//	inferred — the rec's detect signatures, which every rec has (detect.SignaturesForID
//	           falls back to binary-on-PATH), so a rec with no spec is still analyzed
//
// Both are used when both exist: a spec says what the install writes, the signatures say
// what "installed" looks like, and a collision on EITHER is a real collision. Adding a
// rec to the catalog, or an install spec to P2a, automatically extends the analysis —
// nothing here enumerates recs by name.
func RecsFromCatalog(catalog []snapshot.CatalogEntry) []Rec {
	out := make([]Rec, 0, len(catalog))
	for _, c := range catalog {
		r := Rec{ID: c.ID, IncompatibleWith: c.IncompatibleWith}

		// Inferred: what the detector looks for implies what the install wrote.
		r.Surfaces = append(r.Surfaces, SurfacesFromSignatures(c.ID, detect.SignaturesForID(c.ID))...)

		// Declared: the rec's own authored spec, when P2a has one. It does not REPLACE
		// the inferred surfaces — a spec may write files no signature checks (a plugin
		// manifest, a marketplace registry), and those collide too.
		if spec, ok := install.SpecFor(c.ID); ok {
			r.Surfaces = append(r.Surfaces, dedupe(r.Surfaces, SurfacesFromSpec(spec))...)
		}

		sortSurfaces(r.Surfaces)
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// dedupe returns the surfaces in add that are not already described in have. A declared
// surface that merely restates an inferred one adds nothing but noise; the DECLARED one
// is preferred when they describe the same slot+key, because it is the better evidence.
func dedupe(have, add []Surface) []Surface {
	index := make(map[string]int, len(have))
	for i, s := range have {
		index[s.Slot()+"|"+s.Key] = i
	}
	var out []Surface
	for _, s := range add {
		if i, clash := index[s.Slot()+"|"+s.Key]; clash {
			// Same slot+key from both sources: keep ONE, upgraded on both axes. Evidence
			// escalates (declared beats inferred) and so does the op (a declared read must
			// never demote an inferred write — strength only ever increases, or a real
			// collision vanishes).
			if s.Origin == OriginDeclared {
				have[i].Origin = OriginDeclared
			}
			have[i].Op = strongest(have[i].Op, s.Op)
			continue
		}
		out = append(out, s)
	}
	return out
}

// AnalyzeCatalog is the one-call entry point: catalog in, ranked P2b test matrix out.
func AnalyzeCatalog(catalog []snapshot.CatalogEntry) Matrix {
	return TestMatrix(Analyze(RecsFromCatalog(catalog)))
}
