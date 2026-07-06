package economics_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/testutil/goldentest"
)

// costGoldenConfig is a fixed fixture exercising the date-aware price brackets
// and the credit-vs-USD accounting rule (VAL-GOLDEN-009 / VAL-COST-002):
//   - "usd-model" has TWO dated brackets so PriceAt is date-sensitive (a price
//     bump on 2026-06-01), and before-the-earliest resolves to the earliest row.
//   - "credit-model" is credit-priced (100 credits = $1) so CostUSD converts.
//   - Modifiers (fast ×2, batch ×0.5, residency ×1.1) apply after unit conversion.
func costGoldenConfig() config.Config {
	return config.Config{
		CreditsPerUSD: 100,
		Modifiers:     config.Modifiers{Batch: 0.5, DataResidencyUS: 1.1, FastMode: 2.0},
		Models: []config.Model{
			{
				Name: "usd-model",
				Prices: []config.ModelPrice{
					{Effective: config.NewDate(2026, time.January, 1), InputPerMTok: 3, OutputPerMTok: 15, CacheReadPerMTok: 0.3},
					{Effective: config.NewDate(2026, time.June, 1), InputPerMTok: 5, OutputPerMTok: 25, CacheReadPerMTok: 0.5},
				},
			},
			{
				Name:         "credit-model",
				CreditPriced: true,
				Prices: []config.ModelPrice{
					{Effective: config.NewDate(2026, time.January, 1), InputPerMTok: 100, OutputPerMTok: 400},
				},
			},
		},
	}
}

// costCase is one row of the golden table: a (model, date, usage, options)
// coordinate and its computed CostUSD.
type costCase struct {
	label string
	model string
	date  time.Time
	usage config.Usage
	opt   config.CostOptions
}

func d(y int, m time.Month, day int) time.Time { return time.Date(y, m, day, 0, 0, 0, 0, time.UTC) }

// TestCostUSDTableGolden freezes config.CostUSD over the dated/credit boundary
// fixtures (VAL-GOLDEN-009). Any change to a dated bracket, the credit rule, or a
// modifier turns it red. Routed through the single repo helper (VAL-GOLDEN-001).
func TestCostUSDTableGolden(t *testing.T) {
	cfg := costGoldenConfig()
	cases := []costCase{
		{"usd early bracket", "usd-model", d(2026, time.March, 15), config.Usage{InputTokens: 1_000_000}, config.CostOptions{}},
		{"usd bracket boundary (bump day)", "usd-model", d(2026, time.June, 1), config.Usage{InputTokens: 1_000_000}, config.CostOptions{}},
		{"usd late bracket in+out+cacheR", "usd-model", d(2026, time.July, 1), config.Usage{InputTokens: 1_000_000, OutputTokens: 1_000_000, CacheReadTokens: 1_000_000}, config.CostOptions{}},
		{"usd late + batch", "usd-model", d(2026, time.July, 1), config.Usage{InputTokens: 1_000_000}, config.CostOptions{Batch: true}},
		{"usd late + fast+batch+residency", "usd-model", d(2026, time.July, 1), config.Usage{InputTokens: 1_000_000}, config.CostOptions{Batch: true, FastMode: true, DataResidencyUS: true}},
		{"usd before earliest -> earliest row", "usd-model", d(2025, time.December, 1), config.Usage{InputTokens: 1_000_000}, config.CostOptions{}},
		{"credit in only", "credit-model", d(2026, time.March, 1), config.Usage{InputTokens: 1_000_000}, config.CostOptions{}},
		{"credit in+out", "credit-model", d(2026, time.March, 1), config.Usage{InputTokens: 1_000_000, OutputTokens: 1_000_000}, config.CostOptions{}},
		{"credit in + batch", "credit-model", d(2026, time.March, 1), config.Usage{InputTokens: 1_000_000}, config.CostOptions{Batch: true}},
		{"unknown model -> error", "no-such-model", d(2026, time.July, 1), config.Usage{InputTokens: 1_000_000}, config.CostOptions{}},
	}

	var b strings.Builder
	b.WriteString("# config.CostUSD frozen over date-aware brackets + credit/USD boundaries\n")
	b.WriteString("# (VAL-GOLDEN-009 / VAL-COST-002). Columns: <label> => <cost USD> | in,out,cacheR\n")
	b.WriteString("# date | opts. A bracket edit or credit-rule change turns this red.\n")
	for _, c := range cases {
		opts := optString(c.opt)
		cost, err := cfg.CostUSD(c.model, c.date, c.usage, c.opt)
		var costStr string
		if err != nil {
			costStr = "ERR"
		} else {
			costStr = fmt.Sprintf("%.6f", cost)
		}
		fmt.Fprintf(&b, "%-34s => %-10s | in=%d out=%d cacheR=%d | %s | %s\n",
			c.label, costStr,
			c.usage.InputTokens, c.usage.OutputTokens, c.usage.CacheReadTokens,
			c.date.Format("2006-01-02"), opts)
	}

	goldentest.Assert(t, []byte(b.String()), "costusd_table.golden")
}

func optString(o config.CostOptions) string {
	var on []string
	if o.FastMode {
		on = append(on, "fast")
	}
	if o.Batch {
		on = append(on, "batch")
	}
	if o.DataResidencyUS {
		on = append(on, "residency")
	}
	if len(on) == 0 {
		return "-"
	}
	return strings.Join(on, "+")
}
