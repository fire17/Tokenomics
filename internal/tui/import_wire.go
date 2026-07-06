package tui

import (
	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/social"
)

// GAP-002 / #40 — the interactive import flow wiring. The import picker
// (importpicker.go) was fully built + teatest-covered but had no entry point in
// the model's view-state machine; this file gives it one. It reuses the injected
// importFromShare seam — the SAME social.UnpackShare→BuildPlan→Apply machinery as
// the headless `tokenomics msg import` verb — so the TUI review-before-accept flow
// and the CLI stay behavior-identical (no parallel import path, VAL-IMPORT-010).

// openImportFromThread opens the picker (viewImport) for the most recent rec-share
// in the currently-open thread. It is a no-op with an honest toast when the seam
// is unwired (tests / no social) or the thread carries nothing importable — never
// a crash and never a silent swallow.
func (m Model) openImportFromThread() (tea.Model, tea.Cmd) {
	if m.importFromShare == nil {
		m.msgToast = "import unavailable here"
		return m, nil
	}
	share, ok := latestShare(m.msgThreadMsgs)
	if !ok {
		m.msgToast = "no shared recommendations in this thread"
		return m, nil
	}
	plan, current, from, apply, ok := m.importFromShare(share)
	if !ok || len(plan.Items) == 0 {
		m.msgToast = "nothing importable in this share"
		return m, nil
	}
	pm := NewImportPicker(plan, current, from)
	m.importPicker = &pm
	m.importApply = apply
	m.importPrevView = m.view // return here (viewThread) on accept/cancel
	m.view = viewImport
	return m, tea.ClearScreen // geometry differs — clear once (the Settings/M idiom)
}

// updateImport routes a key into the open picker and handles the terminal
// accept/cancel transition. The picker is authored as a standalone model that
// signals completion via tea.Quit; embedded here we DISCARD that quit (it must not
// kill the whole program) and instead read Accepted()/Cancelled() to apply the
// chosen ids or dismiss, then return to the originating view (VAL-IMPORT-014).
func (m Model) updateImport(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.importPicker == nil { // defensive: no picker ⇒ just leave the view
		m.view = m.importPrevView
		return m, tea.ClearScreen
	}
	updated, _ := m.importPicker.Update(key) // discard the picker's tea.Quit cmd
	pm, ok := updated.(importPickerModel)
	if !ok {
		return m, nil
	}
	m.importPicker = &pm

	switch {
	case pm.Accepted():
		ids := pm.SelectedIDs()
		apply := m.importApply
		m.importPicker = nil
		m.importApply = nil
		m.view = m.importPrevView
		switch {
		case apply == nil || len(ids) == 0:
			m.msgToast = "import: nothing selected"
		default:
			if summary, err := apply(ids); err != nil {
				m.msgToast = "import failed: " + err.Error()
			} else {
				m.msgToast = summary
			}
		}
		return m, tea.ClearScreen
	case pm.Cancelled():
		m.importPicker = nil
		m.importApply = nil
		m.view = m.importPrevView
		m.msgToast = "import cancelled"
		return m, tea.ClearScreen
	}
	return m, nil // still reviewing (toggle/navigate)
}

// latestShare returns the most recent rec-share in a thread. msgThreadMsgs is
// seq-sorted ascending, so the last share-kind message is the newest; social's
// exported predicate tolerates the legacy "rec-share" alias (forward-tolerance).
func latestShare(msgs []msg.Message) (msg.Message, bool) {
	for i := len(msgs) - 1; i >= 0; i-- {
		if social.IsShareKind(msgs[i].Kind) {
			return msgs[i], true
		}
	}
	return msg.Message{}, false
}
