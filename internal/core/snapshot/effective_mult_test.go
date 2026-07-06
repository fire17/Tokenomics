package snapshot

import "testing"

// EffectiveMult resolves the per-recommendation tokenomics multiplier through a
// three-way fallback: EffectiveMultiplier (>0) wins, else the legacy
// TokenMultiplier (>0), else the ×1 baseline. Each branch is exercised.
func TestEffectiveMult(t *testing.T) {
	tests := []struct {
		name  string
		entry CatalogEntry
		want  float64
	}{
		{
			name:  "effective_multiplier wins when set",
			entry: CatalogEntry{EffectiveMultiplier: 3.5, TokenMultiplier: 2.0},
			want:  3.5,
		},
		{
			name:  "falls back to token_multiplier when effective is zero",
			entry: CatalogEntry{EffectiveMultiplier: 0, TokenMultiplier: 2.0},
			want:  2.0,
		},
		{
			name:  "falls back to token_multiplier when effective is negative",
			entry: CatalogEntry{EffectiveMultiplier: -1, TokenMultiplier: 2.0},
			want:  2.0,
		},
		{
			name:  "baseline 1.0 when both are zero",
			entry: CatalogEntry{},
			want:  1.0,
		},
		{
			name:  "baseline 1.0 when both are non-positive",
			entry: CatalogEntry{EffectiveMultiplier: 0, TokenMultiplier: -5},
			want:  1.0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.entry.EffectiveMult(); got != tt.want {
				t.Errorf("EffectiveMult() = %v, want %v", got, tt.want)
			}
		})
	}
}
