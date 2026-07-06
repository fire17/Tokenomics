package config

import "testing"

// FIX 3: Parse rejects a structurally-unsound economics table rather than
// silently accepting a fabricated $0 or a negative price. A declared model must
// carry at least one price row, and every per-MTok figure must be ≥ 0. A
// model-less document (forward-compat degradation) still parses.
func TestParse_ValidatesModelPrices(t *testing.T) {
	cases := []struct {
		name    string
		json    string
		wantErr bool
	}{
		{
			name:    "declared model with empty prices is rejected",
			json:    `{"models":[{"name":"x","prices":[]}]}`,
			wantErr: true,
		},
		{
			name:    "declared model with no prices key is rejected",
			json:    `{"models":[{"name":"x"}]}`,
			wantErr: true,
		},
		{
			name:    "negative input price is rejected",
			json:    `{"models":[{"name":"x","prices":[{"effective":"2026-01-01","input_per_mtok":-1}]}]}`,
			wantErr: true,
		},
		{
			name:    "negative cache-write price is rejected",
			json:    `{"models":[{"name":"x","prices":[{"effective":"2026-01-01","cache_write_1h_per_mtok":-0.5}]}]}`,
			wantErr: true,
		},
		{
			name:    "zero-valued figures are allowed (a tier can be free)",
			json:    `{"models":[{"name":"x","prices":[{"effective":"2026-01-01","input_per_mtok":0,"output_per_mtok":0}]}]}`,
			wantErr: false,
		},
		{
			name:    "valid single-row model parses",
			json:    `{"models":[{"name":"x","prices":[{"effective":"2026-01-01","input_per_mtok":5,"output_per_mtok":15}]}]}`,
			wantErr: false,
		},
		{
			name:    "model-less document still parses (forward-compat)",
			json:    `{"schema_version":"9","unknown_future_key":123}`,
			wantErr: false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.json))
			if c.wantErr && err == nil {
				t.Fatalf("Parse(%s) = nil error, want a validation error", c.json)
			}
			if !c.wantErr && err != nil {
				t.Fatalf("Parse(%s) = %v, want no error", c.json, err)
			}
		})
	}
}

// The embedded default table must pass validation (else MustDefault panics and
// every degrade path breaks).
func TestDefault_PassesValidation(t *testing.T) {
	if _, err := Default(); err != nil {
		t.Fatalf("embedded default must pass price validation: %v", err)
	}
}
