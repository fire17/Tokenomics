package tui

import (
	"time"

	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/recoverride"
	"tokenomics/internal/core/snapshot"
)

// USER-OVERRIDE SHADES (recstate #59). A user-set status is rendered in a
// DIFFERENT-BUT-CLOSE shade from the detection-driven one, so green stays
// detection-DRIVEN (VAL-MENU-GREEN-001) yet "I set this myself" is legible at a
// glance. The detected shades are colOK (#3FD07A green) and #E6E8F0 (white); the
// user shades sit one step over on the same hue family:
//
//	detected active    ● dotGreenStyle    #3FD07A   |  user active    ● #22C55E
//	detected available ● dotWhiteStyle     #E6E8F0   |  user available ● #CFE8D8
//	not-installed       ○ dotDimStyle      (same for detected & user)
var (
	userDotGreenStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#22C55E"))
	userDotWhiteStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#CFE8D8"))
)

// recStatusDot returns the status DOT glyph + style for an effective status and its
// origin (recstate #59), superseding recDot's 2-input (Present + active) form with
// the full three-state + provenance rendering. It is a pure function of the merge
// result so the menu row, the detail header, and any future surface render one
// rec's whole state — status AND who set it — from a single call.
func recStatusDot(e recoverride.Effective) (string, lipgloss.Style) {
	user := e.Origin == recoverride.OriginUser
	switch e.Effective {
	case recoverride.StatusActive:
		if user {
			return "●", userDotGreenStyle
		}
		return "●", dotGreenStyle
	case recoverride.StatusAvailable:
		if user {
			return "●", userDotWhiteStyle
		}
		return "●", dotWhiteStyle
	default: // StatusNotInstalled
		return "○", dotDimStyle
	}
}

// recStatusWordFor is the human label for an effective status, with a "(you)"
// suffix when the state is user-set so the detail header reads honestly.
func recStatusWordFor(e recoverride.Effective) string {
	var w string
	switch e.Effective {
	case recoverride.StatusActive:
		w = "active"
	case recoverride.StatusAvailable:
		w = "available (inactive)"
	default:
		w = "not installed"
	}
	if e.Origin == recoverride.OriginUser {
		w += " · you set this"
	}
	return w
}

// cycleStatus advances one rec through the manual-override ring the 'm' key drives:
//
//	not-installed → available → active → AUTO(clear) → not-installed → …
//
// cur is the rec's CURRENT override status ("" when it has no override, i.e. it is
// on AUTO/detected). It returns the next override status to store and clear=true
// when the next stop is AUTO (drop the override, revert to detection). Starting from
// AUTO enters the ring at not-installed, giving the user full manual control in four
// presses and then back to detection.
func cycleStatus(cur string) (status string, clear bool) {
	switch cur {
	case recoverride.StatusNotInstalled:
		return recoverride.StatusAvailable, false
	case recoverride.StatusAvailable:
		return recoverride.StatusActive, false
	case recoverride.StatusActive:
		return "", true // → AUTO
	default: // "" (AUTO/no override) or anything unexpected
		return recoverride.StatusNotInstalled, false
	}
}

// loadRecOverrides loads the persisted status overrides, tolerating a missing/
// unreadable file by returning an empty store (first-run parity with rec order).
func loadRecOverrides() recoverride.Store {
	s, _ := recoverride.Load()
	return s
}

// effectiveFor resolves a catalog row against the persisted overrides for
// rendering — the per-row form of recoverride.Merge. The base status folds in the
// EPHEMERAL SPACE what-if set (recstate #11): a space-deactivated present rec is
// AVAILABLE (white), a space-activated one is ACTIVE — exactly what recDot rendered.
// A persisted user override then WINS over that session base (recstate #59).
func (m Model) effectiveFor(e snapshot.CatalogEntry) recoverride.Effective {
	det := recoverride.DetectedStatus(e)
	if e.Present && !m.recActive(e) {
		det = recoverride.StatusAvailable // space-deactivated this session
	} else if !e.Present && m.recActive(e) {
		det = recoverride.StatusActive // space-activated this session
	}
	var ov *recoverride.Override
	if o, ok := m.recOverrides.Get(e.ID); ok {
		o := o
		ov = &o
	}
	return recoverride.Resolve(e.ID, det, ov)
}

// cycleOverride advances the focused rec through the manual-override ring and
// PERSISTS it (the 'm' key). Save errors surface as a transient toggleNote; the
// in-memory store is always updated so the UI reflects the choice immediately.
func (m Model) cycleOverride() Model {
	e, ok := m.focusedEntry()
	if !ok {
		return m
	}
	m.submitNotice = ""
	cur := ""
	if o, ok := m.recOverrides.Get(e.ID); ok {
		cur = o.Status
	}
	next, clear := cycleStatus(cur)
	if clear {
		m.recOverrides.Clear(e.ID)
		m.toggleNote = e.Title + " → auto (detected)"
	} else {
		_ = m.recOverrides.Set(e.ID, next, time.Now())
		m.toggleNote = e.Title + " → " + next + " (you set this)"
	}
	if _, err := recoverride.Save(m.recOverrides); err != nil {
		m.toggleNote = "override not saved: " + err.Error()
	}
	return m
}
