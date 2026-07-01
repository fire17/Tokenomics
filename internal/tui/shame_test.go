package tui

import (
	"strings"
	"testing"

	"tokenomics/internal/core/detect"
)

// #33: the PowerShell shame line is shown ONLY under PowerShell; POSIX shells (the
// default in tests) show nothing. When PowerShell is flagged, the header carries the
// seeded teasing line from detect.ShameLine.
func TestShame_OnlyUnderPowerShell(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)

	// Default (POSIX): no shame line, in shameView or the composed header.
	if got := m.shameView(); got != "" {
		t.Errorf("non-PowerShell shameView should be empty, got %q", plain(got))
	}
	if strings.Contains(plain(m.headerView()), "⚡") {
		t.Error("non-PowerShell header must not carry a shame line")
	}

	// PowerShell: the header carries the seeded teasing line, painted (has ANSI).
	m.shamePowerShell = true
	m.shameSeed = 12345
	want := detect.ShameLine(12345).Text
	if got := plain(m.shameView()); !strings.Contains(got, want) {
		t.Errorf("shameView = %q, want it to contain the seeded line %q", got, want)
	}
	if !strings.Contains(plain(m.headerView()), want) {
		t.Error("PowerShell header should carry the shame line")
	}
	if m.shameView() == plain(m.shameView()) {
		t.Error("shame line should be colored (carry ANSI styling)")
	}
}
