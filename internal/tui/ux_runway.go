package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"tokenomics/internal/core/snapshot"
)

// ux_runway.go implements UX backlog item #20 — "Budget Runway Forecast". It
// extrapolates the current month-to-date burn into a projected month-END total
// and (given a budget ceiling) an ETA for when that ceiling is hit, wrapped in a
// low/expected/high band that TIGHTENS as the calendar month fills — e.g.
// "$142 projected month-end (▲18% vs last month) · budget hit in ~6 days."
//
// This is deliberately distinct from the shipped rec-projection (projection.go),
// which projects the tokenomics MULTIPLIER of a chosen recommendation set. This
// projects the CALENDAR-MONTH spend and the budget ceiling, i.e. a forward
// forecast in real dollars and days.
//
// The core (ForecastRunway / forecast) is a PURE function of the snapshot + a
// budget number — no Model, styles, or terminal state — so it is trivially
// testable and reusable by the headless surface. The render helpers layer the
// existing package styles/formatters on top.

// RunwayForecast is the computed forward forecast for the current calendar
// month. All dollar figures are on the same basis as the snapshot's month
// window. It is a speculative DISPLAY forecast derived from real snapshot
// numbers (month-to-date spend + elapsed time), never an asserted future fact —
// the band and the "as of" position communicate the uncertainty honestly.
type RunwayForecast struct {
	// AsOf is the snapshot's generation time — the moment the forecast is anchored
	// to (its position within the month drives the extrapolation and band width).
	AsOf time.Time
	// DaysInMonth is the number of days in AsOf's calendar month (28–31).
	DaysInMonth float64
	// ElapsedDays is how much of the month has already passed at AsOf (fractional,
	// including the partial current day).
	ElapsedDays float64
	// MonthFraction is ElapsedDays/DaysInMonth, clamped to (0,1]. The band width
	// scales with the REMAINING fraction (1-MonthFraction), so it tightens toward
	// month end.
	MonthFraction float64

	// MonthToDateUSD is the spend so far this month (the floor of every
	// projection — you cannot un-spend it).
	MonthToDateUSD float64
	// DailyBurnUSD is the expected average daily burn (MonthToDateUSD/ElapsedDays).
	DailyBurnUSD float64

	// ProjectedLow / ProjectedExpected / ProjectedHigh are the low/expected/high
	// projected month-END totals. Expected = burn × DaysInMonth; Low/High bracket
	// it by a spread that shrinks as the month fills. Low is clamped to never fall
	// below MonthToDateUSD.
	ProjectedLow      float64
	ProjectedExpected float64
	ProjectedHigh     float64

	// PrevMonthUSD is a best-effort total for the PREVIOUS calendar month, summed
	// from the daily series when it reaches back that far. HasPrevMonth is false
	// (and PrevMonthUSD 0) when the series does not cover the prior month, so the
	// "vs last month" delta is omitted rather than fabricated.
	PrevMonthUSD float64
	HasPrevMonth bool
	// DeltaPct is the expected month-end total vs last month, as a signed fraction
	// (0.18 = +18%). Only meaningful when HasPrevMonth is true.
	DeltaPct float64

	// Budget is the monthly budget ceiling the forecast was run against (0 = no
	// budget configured; the ETA fields are then inert).
	Budget float64
	// BudgetETADays is the projected number of days from AsOf until MonthToDate
	// spend reaches Budget at the current burn. 0 when already at/over budget;
	// negative-guarded to 0. Only meaningful when Budget > 0 and DailyBurnUSD > 0.
	BudgetETADays float64
	// BudgetHitDate is AsOf + BudgetETADays.
	BudgetHitDate time.Time
	// BudgetState classifies the budget outlook (see BudgetState constants).
	BudgetState BudgetState

	// HasData reports whether the forecast is meaningful (a valid month position
	// with elapsed time). Callers should omit the widget when false.
	HasData bool
}

// BudgetState classifies a forecast's relationship to the configured budget.
type BudgetState int

const (
	// BudgetNone is the state when no budget is configured (Budget <= 0).
	BudgetNone BudgetState = iota
	// BudgetOver is the state when month-to-date spend has ALREADY exceeded the budget.
	BudgetOver
	// BudgetHitThisMonth is the state when spend is on track to cross the budget before month end.
	BudgetHitThisMonth
	// BudgetSafe is the state when spend is projected to finish the month under budget.
	BudgetSafe
)

// forecastSpreadCap / forecastSpreadBase bound the band's half-width. The spread
// runs (base + cvWeight×cv) × remainingFraction, so at month start it is widest
// and it collapses toward 0 at month end. These are deliberate DISPLAY
// heuristics for "how much the un-elapsed month can still swing", not measured
// error bars.
const (
	forecastSpreadBase = 0.20
	forecastSpreadCV   = 0.80
	forecastSpreadCap  = 0.75
)

// minElapsedDays floors the elapsed-time divisor so a forecast taken in the very
// first hours of a month does not explode to an absurd projection; the wide
// (remaining≈1) band already flags the low confidence.
const minElapsedDays = 0.25

// ForecastRunway is the PURE core: given a snapshot and a monthly budget ceiling
// (pass 0 for "no budget"), it computes the month-end projection band and, if a
// budget is set, the budget-ceiling ETA. It anchors to the snapshot's
// GeneratedAt (falling back to time.Now when unset) and derives everything from
// the month window + daily series.
func ForecastRunway(s snapshot.Snapshot, budget float64) RunwayForecast {
	asOf := s.GeneratedAt
	if asOf.IsZero() {
		asOf = time.Now()
	}
	return forecast(asOf, monthlySpendUSD(s), s.DailySeries, budget)
}

// forecast is ForecastRunway with the inputs already extracted, so tests can
// drive it with an explicit as-of time and month-to-date figure without building
// a whole snapshot.
func forecast(asOf time.Time, monthToDate float64, series []snapshot.DailyPoint, budget float64) RunwayForecast {
	f := RunwayForecast{AsOf: asOf, MonthToDateUSD: monthToDate, Budget: budget}

	start := time.Date(asOf.Year(), asOf.Month(), 1, 0, 0, 0, 0, asOf.Location())
	next := start.AddDate(0, 1, 0)
	f.DaysInMonth = next.Sub(start).Hours() / 24
	f.ElapsedDays = asOf.Sub(start).Hours() / 24
	if f.ElapsedDays <= 0 || f.DaysInMonth <= 0 {
		// Degenerate month position (e.g. the exact first instant) — cannot forecast.
		f.BudgetState = budgetStateNone(budget)
		return f
	}
	f.HasData = true

	elapsed := math.Max(f.ElapsedDays, minElapsedDays)
	f.MonthFraction = f.ElapsedDays / f.DaysInMonth
	if f.MonthFraction > 1 {
		f.MonthFraction = 1
	}

	if monthToDate < 0 {
		monthToDate = 0
		f.MonthToDateUSD = 0
	}
	f.DailyBurnUSD = monthToDate / elapsed
	f.ProjectedExpected = f.DailyBurnUSD * f.DaysInMonth

	// Band: widest early, tightening to ~0 at month end. The coefficient of
	// variation of recent daily spend widens a volatile month's band.
	remaining := 1 - f.MonthFraction
	if remaining < 0 {
		remaining = 0
	}
	cv := dailyCostCV(series)
	spread := (forecastSpreadBase + forecastSpreadCV*cv) * remaining
	if spread > forecastSpreadCap {
		spread = forecastSpreadCap
	}
	f.ProjectedLow = f.ProjectedExpected * (1 - spread)
	if f.ProjectedLow < monthToDate {
		f.ProjectedLow = monthToDate // you cannot end below what you've already spent
	}
	f.ProjectedHigh = f.ProjectedExpected * (1 + spread)

	// Previous-month comparison (best effort from the daily series).
	f.PrevMonthUSD, f.HasPrevMonth = prevMonthTotal(asOf, series)
	if f.HasPrevMonth && f.PrevMonthUSD > 0 {
		f.DeltaPct = (f.ProjectedExpected - f.PrevMonthUSD) / f.PrevMonthUSD
	}

	// Budget ceiling ETA.
	f.BudgetState = budgetStateNone(budget)
	if budget > 0 {
		switch {
		case monthToDate >= budget:
			f.BudgetState = BudgetOver
			f.BudgetETADays = 0
			f.BudgetHitDate = asOf
		case f.DailyBurnUSD > 0:
			eta := (budget - monthToDate) / f.DailyBurnUSD
			f.BudgetETADays = eta
			f.BudgetHitDate = asOf.Add(time.Duration(eta * float64(24*time.Hour)))
			// Hit "this month" if the ceiling falls on/before the last day.
			if monthToDate+f.DailyBurnUSD*(f.DaysInMonth-f.ElapsedDays) >= budget {
				f.BudgetState = BudgetHitThisMonth
			} else {
				f.BudgetState = BudgetSafe
			}
		default:
			f.BudgetState = BudgetSafe
		}
	}
	return f
}

func budgetStateNone(budget float64) BudgetState {
	if budget <= 0 {
		return BudgetNone
	}
	return BudgetSafe
}

// dailyCostCV returns the coefficient of variation (stddev/mean) of the non-zero
// daily costs in the series, clamped to [0,1]. It informs the band width: a
// spiky month gets a wider band. Returns 0 for an empty/flat series.
func dailyCostCV(series []snapshot.DailyPoint) float64 {
	var vals []float64
	for _, p := range series {
		if p.CostUSD > 0 {
			vals = append(vals, p.CostUSD)
		}
	}
	if len(vals) < 2 {
		return 0
	}
	var sum float64
	for _, v := range vals {
		sum += v
	}
	mean := sum / float64(len(vals))
	if mean <= 0 {
		return 0
	}
	var ss float64
	for _, v := range vals {
		d := v - mean
		ss += d * d
	}
	std := math.Sqrt(ss / float64(len(vals)))
	cv := std / mean
	if cv < 0 {
		cv = 0
	}
	if cv > 1 {
		cv = 1
	}
	return cv
}

// prevMonthTotal sums the series' daily costs that fall within the calendar
// month BEFORE asOf. Returns ok=false when the series carries no day from that
// month (a trailing-window series usually will not reach back a full month), so
// the caller omits the delta rather than comparing against a partial total.
func prevMonthTotal(asOf time.Time, series []snapshot.DailyPoint) (float64, bool) {
	prev := asOf.AddDate(0, -1, 0)
	py, pm := prev.Year(), prev.Month()
	var total float64
	var found bool
	for _, p := range series {
		d, err := time.Parse("2006-01-02", p.Date)
		if err != nil {
			continue
		}
		if d.Year() == py && d.Month() == pm {
			total += p.CostUSD
			found = true
		}
	}
	return total, found
}

// FormatRunway renders the forecast as a plain (uncolored) one-liner — the form
// the headless/plain surfaces and tests can rely on — e.g.
// "$142.00 projected month-end (▲18% vs last month) · budget hit in ~6 days".
// Returns "" when the forecast has no data.
func FormatRunway(f RunwayForecast) string {
	if !f.HasData {
		return ""
	}
	parts := []string{fmt.Sprintf("%s projected month-end", fmtUSD(f.ProjectedExpected))}
	if d := f.deltaText(); d != "" {
		parts[0] += " (" + d + ")"
	}
	if b := f.budgetText(); b != "" {
		parts = append(parts, b)
	}
	return strings.Join(parts, " · ")
}

// deltaText is the "▲18% vs last month" fragment (plain), or "" when there is no
// prior-month baseline.
func (f RunwayForecast) deltaText() string {
	if !f.HasPrevMonth || f.PrevMonthUSD <= 0 {
		return ""
	}
	arrow := "▲"
	pct := f.DeltaPct
	if pct < 0 {
		arrow = "▼"
		pct = -pct
	}
	return fmt.Sprintf("%s%.0f%% vs last month", arrow, pct*100)
}

// budgetText is the "budget hit in ~6 days" / "over budget" fragment (plain), or
// "" when no budget is configured.
func (f RunwayForecast) budgetText() string {
	switch f.BudgetState {
	case BudgetOver:
		return fmt.Sprintf("over budget (%s of %s)", fmtUSD(f.MonthToDateUSD), fmtUSD(f.Budget))
	case BudgetHitThisMonth:
		return fmt.Sprintf("budget hit in %s", etaDays(f.BudgetETADays))
	case BudgetSafe:
		return fmt.Sprintf("under %s budget", fmtUSD(f.Budget))
	default:
		return ""
	}
}

// etaDays formats a fractional day count as a human "~N day(s)" / "<1 day".
func etaDays(days float64) string {
	if days < 1 {
		return "<1 day"
	}
	n := int(math.Round(days))
	if n == 1 {
		return "~1 day"
	}
	return fmt.Sprintf("~%d days", n)
}

// RenderRunway renders the forecast as a single styled line for the interactive
// TUI: the projected total accented, the vs-last-month delta colored by
// direction (down=green/good, up=amber), and the budget clause colored by state
// (over=red, hit-this-month=amber, safe=green). Returns "" when there is no data.
func RenderRunway(f RunwayForecast) string {
	if !f.HasData {
		return ""
	}
	out := accentStyle.Render(fmtUSD(f.ProjectedExpected)) +
		dimStyle.Render(" projected month-end")

	if f.HasPrevMonth && f.PrevMonthUSD > 0 {
		st := okStyle // spending less than last month is good
		if f.DeltaPct > 0 {
			st = warnStyle
		}
		out += dimStyle.Render(" (") + st.Render(f.deltaText()) + dimStyle.Render(")")
	}

	if bt := f.budgetText(); bt != "" {
		out += dimStyle.Render(" · ") + budgetStyleFor(f.BudgetState).Render(bt)
	}
	return out
}

// budgetStyleFor maps a budget state to a package style so the clause reads at a
// glance: over=red(warn escalated), hit-this-month=amber, safe=green.
func budgetStyleFor(state BudgetState) interface {
	Render(...string) string
} {
	switch state {
	case BudgetOver:
		return warnStyle // amber; red hue is reserved for the heat ramp
	case BudgetHitThisMonth:
		return warnStyle
	case BudgetSafe:
		return okStyle
	default:
		return dimStyle
	}
}

// RenderRunwayBand draws a compact fixed-width band gauge showing the low →
// expected → high projected total across the visible span, with the budget
// ceiling marked ('|') when set and in range. Width is the inner character
// width (a sane minimum is enforced). Returns "" when there is no data.
func RenderRunwayBand(f RunwayForecast, width int) string {
	if !f.HasData {
		return ""
	}
	if width < 12 {
		width = 12
	}
	lo, hi := f.ProjectedLow, f.ProjectedHigh
	// The visible axis spans low..high, extended to include the budget marker.
	axisLo, axisHi := lo, hi
	if f.Budget > 0 {
		axisLo = math.Min(axisLo, f.Budget)
		axisHi = math.Max(axisHi, f.Budget)
	}
	if axisHi <= axisLo {
		axisHi = axisLo + 1
	}
	pos := func(v float64) int {
		p := int(math.Round((v - axisLo) / (axisHi - axisLo) * float64(width-1)))
		if p < 0 {
			p = 0
		}
		if p > width-1 {
			p = width - 1
		}
		return p
	}
	cells := make([]rune, width)
	for i := range cells {
		cells[i] = '─'
	}
	loP, expP, hiP := pos(lo), pos(f.ProjectedExpected), pos(hi)
	for i := loP; i <= hiP && i < width; i++ {
		cells[i] = '━'
	}
	cells[loP] = '['
	cells[hiP] = ']'
	cells[expP] = '◆'
	bar := okStyle.Render(string(cells))
	if f.Budget > 0 {
		bp := pos(f.Budget)
		runes := []rune(string(cells))
		runes[bp] = '│'
		// Recolor: budget marker in its state color, band in ok/green.
		left := okStyle.Render(string(runes[:bp]))
		mark := budgetStyleFor(f.BudgetState).Render("│")
		right := okStyle.Render(string(runes[bp+1:]))
		bar = left + mark + right
	}
	label := dimStyle.Render(fmtUSD(lo)) + " " + bar + " " + dimStyle.Render(fmtUSD(hi))
	return label
}

// RenderRunwayPanel builds the full bordered "Budget Runway" panel: the styled
// one-line forecast, the band gauge, and an "as of day N/M" freshness footer.
// It reuses the shipped panel() frame so it drops into the dashboard's panel
// column. Returns "" when there is no data (caller omits the panel).
func RenderRunwayPanel(f RunwayForecast, width int) string {
	if !f.HasData {
		return ""
	}
	lines := []string{RenderRunway(f)}
	if band := RenderRunwayBand(f, bandWidthFor(width)); band != "" {
		lines = append(lines, band)
	}
	lines = append(lines, dimStyle.Render(fmt.Sprintf(
		"as of day %d/%d · burn %s/day",
		int(math.Ceil(f.ElapsedDays)), int(f.DaysInMonth), fmtUSD(f.DailyBurnUSD),
	)))
	return panel("Budget Runway", strings.Join(lines, "\n"))
}

// bandWidthFor derives the gauge's inner width from a target panel width,
// leaving room for the two $ labels and the border padding. Falls back to a sane
// default when width is unset (0).
func bandWidthFor(width int) int {
	if width <= 0 {
		return 24
	}
	inner := width - 24 // two $ labels + spacing + border padding
	if inner < 12 {
		inner = 12
	}
	if inner > 48 {
		inner = 48
	}
	return inner
}

// RenderRunwayLine is the one-call convenience for callers that just want the
// styled status line for a snapshot + budget (0 = no budget). Returns "" when
// the snapshot cannot support a forecast.
func RenderRunwayLine(s snapshot.Snapshot, budget float64) string {
	return RenderRunway(ForecastRunway(s, budget))
}
