package snapshot

import "testing"

// SavingsPercent is the SINGLE programmatic derivation of the token-saving %
// implied by a recommendation's multiplier: (1 − 1/M) × 100, rounded, and 0 at or
// below the ×1 baseline. It resolves M through EffectiveMult(), so the legacy
// TokenMultiplier fallback path is exercised too. The percentages must be COMPUTED
// (never hand-typed), so this pins the exact rounded values fire17 called out.
func TestSavingsPercent(t *testing.T) {
	tests := []struct {
		name  string
		entry CatalogEntry
		want  int
	}{
		{"zero multiplier → baseline 0%", CatalogEntry{}, 0},
		{"half multiplier (<1) saves nothing", CatalogEntry{EffectiveMultiplier: 0.5}, 0},
		{"exactly baseline ×1 → 0%", CatalogEntry{EffectiveMultiplier: 1}, 0},
		{"×1.5 → 33%", CatalogEntry{EffectiveMultiplier: 1.5}, 33},
		{"×2 → 50%", CatalogEntry{EffectiveMultiplier: 2}, 50},
		{"×4 → 75%", CatalogEntry{EffectiveMultiplier: 4}, 75},
		{"×10 → 90%", CatalogEntry{EffectiveMultiplier: 10}, 90},
		{"×40 → 98%", CatalogEntry{EffectiveMultiplier: 40}, 98},
		// Legacy TokenMultiplier-only entry resolves M via EffectiveMult() → 50%.
		{"token-multiplier fallback ×2 → 50%", CatalogEntry{TokenMultiplier: 2}, 50},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.entry.SavingsPercent(); got != tt.want {
				t.Errorf("SavingsPercent() = %d, want %d (M=%.4g)", got, tt.want, tt.entry.EffectiveMult())
			}
		})
	}
}
