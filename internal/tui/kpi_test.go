package tui

import (
	"strings"
	"testing"
)

// KPI-STRIP-001: the top-bar KPI strip surfaces the headline snapshot numbers —
// recent (1M) + lifetime spend, the compounding tokenomics ×, the rating grade,
// and the dollar value of tokens saved — all read from the snapshot verbatim.
func TestKPIStrip_ShowsHeadlineNumbers(t *testing.T) {
	s := fixtureSnapshot()
	out := plain(kpiStrip(s, 0))
	for _, want := range []string{
		"1M", "$13.01", // 1M window spend
		"total", "$210.00", // lifetime spend
		"tokenomics", "×1.3", // compounding multiplier
		"rating", "C", // grade
		"saved", "$185.00", // tokens saved $
	} {
		if !strings.Contains(out, want) {
			t.Errorf("KPI strip missing %q in:\n%s", want, out)
		}
	}
}

// KPI-STRIP-002: the strip is width-responsive — a narrow width keeps the leading
// KPIs and never exceeds the width, while width<=0 is unconstrained.
func TestKPIStrip_WidthResponsive(t *testing.T) {
	s := fixtureSnapshot()

	full := plain(kpiStrip(s, 0))
	if !strings.Contains(full, "saved") {
		t.Fatalf("unconstrained strip should contain every KPI, got:\n%s", full)
	}

	narrow := plain(kpiStrip(s, 18))
	if w := len([]rune(narrow)); w > 18 {
		t.Errorf("narrow strip width = %d, want <= 18: %q", w, narrow)
	}
	if !strings.Contains(narrow, "1M") {
		t.Errorf("narrow strip should keep the leading KPI, got: %q", narrow)
	}
}

// KPI-STRIP-003: the strip appears in the composed dashboard header for every
// interactive view (dashboard/menu/compare) since it lives in the shared header.
func TestKPIStrip_InHeaderAllViews(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width = 160
	for _, v := range []viewState{viewDashboard, viewMenu, viewCompare} {
		m.view = v
		if !strings.Contains(plain(m.headerView()), "tokenomics ×") {
			t.Errorf("header for view %d missing KPI strip", v)
		}
	}
}
