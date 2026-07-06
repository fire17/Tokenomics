package registry

import (
	"testing"

	"tokenomics/internal/core/snapshot"
)

// TestEffectiveMultMirrorInvariant pins the deliberate leaf-mirror between
// registry.Recommendation.EffectiveMult (registry.go) and
// snapshot.CatalogEntry.EffectiveMult (snapshot.go). snapshot is a stdlib-only
// leaf (VAL-ARCH-001) so it CANNOT import registry — the fallback logic is
// duplicated by hand in both packages. registry CAN import snapshot, so this test
// exercises both implementations across the same table and asserts byte-identical
// results. If the two ever drift, the compounding engine (which reads the registry
// value) and any frontend scoring off the snapshot value would silently disagree.
func TestEffectiveMultMirrorInvariant(t *testing.T) {
	cases := []struct {
		name      string
		effective float64
		token     float64
		bandMin   float64 // display-only band; MUST NOT affect EffectiveMult
		bandMax   float64
		want      float64
	}{
		{"both zero -> baseline", 0, 0, 0, 0, 1.0},
		{"token only (legacy fallback)", 0, 2.5, 0, 0, 2.5},
		{"effective only", 3.0, 0, 0, 0, 3.0},
		{"effective wins over token", 3.0, 2.5, 0, 0, 3.0},
		{"negative token -> baseline", 0, -1, 0, 0, 1.0},
		{"negative effective falls through to token", -2, 4, 0, 0, 4},
		{"full band ignored, effective used", 3.0, 2.5, 2.0, 4.0, 3.0},
		{"partial band (max only) ignored", 0, 1.8, 0, 5.0, 1.8},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := Recommendation{
				EffectiveMultiplier: c.effective,
				TokenMultiplier:     c.token,
				MultiplierMin:       c.bandMin,
				MultiplierMax:       c.bandMax,
			}
			entry := snapshot.CatalogEntry{
				EffectiveMultiplier: c.effective,
				TokenMultiplier:     c.token,
				MultiplierMin:       c.bandMin,
				MultiplierMax:       c.bandMax,
			}
			gotReg := rec.EffectiveMult()
			gotSnap := entry.EffectiveMult()
			if gotReg != gotSnap {
				t.Fatalf("mirror drift: registry=%v snapshot=%v (case %q)", gotReg, gotSnap, c.name)
			}
			if gotReg != c.want {
				t.Fatalf("EffectiveMult = %v, want %v (case %q)", gotReg, c.want, c.name)
			}
		})
	}
}
