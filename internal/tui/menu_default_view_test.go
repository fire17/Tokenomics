package tui

import "testing"

// TestDefaultLandingView: the recommendations menu is the default launch screen
// (VAL-MENU-NAV) for returning users, while first-run users land on the dashboard
// so the quick-wins onboarding card shows once.
func TestDefaultLandingView(t *testing.T) {
	if got := defaultLandingView(false); got != viewMenu {
		t.Errorf("returning user should land on the recommendations menu, got %v", got)
	}
	if got := defaultLandingView(true); got != viewDashboard {
		t.Errorf("first-run user should land on the dashboard (onboarding card), got %v", got)
	}
}
