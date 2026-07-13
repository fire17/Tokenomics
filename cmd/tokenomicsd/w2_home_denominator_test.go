package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// VAL-FLEET-033 (client half): the v1 home must never divide a roster-wide status
// counter by `aggregate_devs`.
//
// The defect this pins was live on the landing page: "FLEET HEALTH — 1450%
// online". `online` (29) counts the whole roster; `aggregate_devs` (2) counts only
// the consented, multiplier-carrying devices that weight the aggregate. The ratio
// is meaningless and renders as a number no one can read as anything but broken.
// The same wrong denominator drove policy-compliance (1 on-latest of 30 rendered
// as 50%).
//
// The server now publishes `devs` (the roster) and home.tsx routes every status
// ratio through rosterOf(). This test fails if anyone reaches back for
// aggregate_devs as a denominator — the one use that is legitimate ("N devices
// weighted", a LABEL, not a divisor) stays allowed.
func TestV1HomeRosterDenominator(t *testing.T) {
	const path = "../../web/src/views/home.tsx"
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	home := string(src)

	// The honest seam must exist and be the single source of the denominator.
	if !strings.Contains(home, "function rosterOf(") {
		t.Fatal("home.tsx: rosterOf() is gone — the roster denominator seam (VAL-FLEET-033) must stay")
	}
	if !strings.Contains(home, "summary?.devs") {
		t.Error("home.tsx: rosterOf() must read the server's roster field (summary.devs), not re-derive a fleet size")
	}

	// Any arithmetic that divides by aggregate_devs is the bug returning. The
	// weighted count may still be READ (the multiplier card labels "N devices
	// weighted") — it may not be a divisor.
	divisor := regexp.MustCompile(`/\s*(s|summary)\??\.aggregate_devs`)
	if loc := divisor.FindString(home); loc != "" {
		t.Errorf("home.tsx divides by aggregate_devs (%q): that is the 1450%%-online bug. "+
			"Roster-wide counters (online/stale/revoked/on_latest/drift) divide by rosterOf(), "+
			"which reads summary.devs", loc)
	}

	// The three cards that carry a ratio must all be on the roster seam.
	for _, card := range []string{"function HealthCard(", "function HealthRing(", "function ComplianceCard("} {
		i := strings.Index(home, card)
		if i < 0 {
			t.Errorf("home.tsx: %s not found — did the summary band get restructured?", card)
			continue
		}
		body := home[i:]
		if end := strings.Index(body[1:], "\nfunction "); end >= 0 {
			body = body[:end]
		}
		if !strings.Contains(body, "rosterOf(") {
			t.Errorf("home.tsx: %s does not take its denominator from rosterOf() — "+
				"a status ratio there would divide by the wrong fleet size", card)
		}
	}
}
