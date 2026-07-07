package tui

import (
	"os"
	"testing"
)

// skipFrameDeadlineOnCI skips teatest frame-deadline tests on shared GitHub
// Actions runners, where terminal frame rendering routinely blows the WaitFor
// deadline (live runs 28867241845 / 28893621092: different tests red on
// different legs each run — a runner-load lottery, not a product defect).
// These tests stay FULLY enforced locally and in the pre-push `make ci`
// battery, which remains the merge gate's single source of truth (ADR-Q1).
func skipFrameDeadlineOnCI(t *testing.T) {
	t.Helper()
	if os.Getenv("GITHUB_ACTIONS") != "" {
		t.Skip("teatest frame deadline flakes on slow shared CI runners; enforced locally + pre-push")
	}
}
