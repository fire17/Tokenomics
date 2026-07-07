package tui

import (
	"bytes"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	teatest "github.com/charmbracelet/x/exp/teatest/v2"

	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/social"
	"tokenomics/internal/core/usercatalog"
)

func mkPickerRec(id string, mult float64) registry.Recommendation {
	return registry.Recommendation{
		ID: id, Title: "Rec " + id, Description: "a real description",
		EffectiveMultiplier: mult, Category: "authored",
	}
}

// testImportPlan classifies a two-rec inbound share against an empty catalog
// (both New, selectable by default).
func testImportPlan(t *testing.T) social.ImportPlan {
	t.Helper()
	set := social.ShareSet{Recs: []registry.Recommendation{
		mkPickerRec("peer-hi", 2.5),
		mkPickerRec("peer-lo", 1.2),
	}}
	return social.BuildPlan(set, nil, usercatalog.Store{}, social.DefaultConfig())
}

// VAL-IMPORT-014: a teatest frame of the import picker (viewImport) shows the
// peer's multiplier attributed as a CLAIM ("Peer X claims ×N") and the projected
// downstream multiplier ("projected ×A -> ×B") BEFORE the accept action.
func TestImportPicker_Frame(t *testing.T) {
	skipFrameDeadlineOnCI(t)
	plan := testImportPlan(t)
	tm := teatest.NewTestModel(t, NewImportPicker(plan, usercatalog.Store{}, "dev_peer"),
		teatest.WithInitialTermSize(120, 40))

	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("Peer dev_peer claims ×2.5")) && // attribution-as-claim
			bytes.Contains(b, []byte("projected ×1 -> ×2.5")) && // ×A→×B preview before accept
			bytes.Contains(b, []byte("[x]")) // selectable by default
	}, teatest.WithDuration(10*time.Second))

	// esc cancels the review without any mutation (review is side-effect-free).
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEsc})
	tm.WaitFinished(t, teatest.WithFinalTimeout(10*time.Second))
}

// VAL-IMPORT-006/007 (picker interaction): space toggles a rec's selection and
// enter accepts the SELECTED subset — the input to the apply path. Driven via
// direct Update calls (robust, no interaction-timing flake).
func TestImportPicker_ToggleAndAccept(t *testing.T) {
	plan := testImportPlan(t)
	var m tea.Model = NewImportPicker(plan, usercatalog.Store{}, "dev_peer")

	// Both selected by default.
	if got := m.(importPickerModel).SelectedIDs(); len(got) != 2 {
		t.Fatalf("default selection = %v, want both recs", got)
	}
	// Space deselects the rec under the cursor (peer-hi at index 0).
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	if got := m.(importPickerModel).SelectedIDs(); len(got) != 1 || got[0] != "peer-lo" {
		t.Fatalf("after toggle, selection = %v, want [peer-lo]", got)
	}
	if !bytes.Contains([]byte(m.(importPickerModel).render()), []byte("[ ]")) {
		t.Fatal("deselected rec must render an empty checkbox")
	}
	// Move down and deselect peer-lo too.
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	if got := m.(importPickerModel).SelectedIDs(); len(got) != 0 {
		t.Fatalf("after deselecting both, selection = %v, want none", got)
	}
	// Enter accepts.
	m, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.(importPickerModel).Accepted() {
		t.Fatal("enter must mark the picker accepted")
	}
	if cmd == nil {
		t.Fatal("enter must return a Quit command")
	}
}
