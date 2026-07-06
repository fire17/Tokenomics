package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/social"
	"tokenomics/internal/core/usercatalog"
)

// fakeImportSeam stands in for the production tuiImportFromShare wiring: it returns
// a canned classified plan plus an apply closure that records the ids it was asked
// to import (so a test can assert the picker's selection reached the apply path).
func fakeImportSeam(plan social.ImportPlan, gotIDs *[]string) func(msg.Message) (social.ImportPlan, usercatalog.Store, string, func([]string) (string, error), bool) {
	return func(share msg.Message) (social.ImportPlan, usercatalog.Store, string, func([]string) (string, error), bool) {
		apply := func(ids []string) (string, error) {
			*gotIDs = append([]string(nil), ids...)
			return "imported test", nil
		}
		return plan, usercatalog.Store{}, "dev_peer", apply, true
	}
}

// TestLatestShare_PicksNewestShare: latestShare returns the newest share-kind
// message in a seq-ascending thread and reports ok=false when none is present.
func TestLatestShare_PicksNewestShare(t *testing.T) {
	msgs := []msg.Message{
		{Kind: "chat", ClientUUID: "c1"},
		{Kind: "share", ClientUUID: "s1"},
		{Kind: "chat", ClientUUID: "c2"},
		{Kind: "share", ClientUUID: "s2"},
	}
	got, ok := latestShare(msgs)
	if !ok || got.ClientUUID != "s2" {
		t.Fatalf("latestShare = (%q,%v), want (s2,true)", got.ClientUUID, ok)
	}
	if _, ok := latestShare([]msg.Message{{Kind: "chat"}}); ok {
		t.Fatal("latestShare found a share in a share-less thread")
	}
	// Forward-tolerance: the legacy "rec-share" alias still counts as a share.
	if _, ok := latestShare([]msg.Message{{Kind: "rec-share"}}); !ok {
		t.Fatal("latestShare must accept the legacy rec-share alias")
	}
}

// TestImportWiring_OpenAcceptApplies drives the full entry→accept path: 'I' opens
// the picker (viewImport) for the thread's share, and enter hands the SELECTED ids
// to the bound apply closure, then returns to the originating view with a summary
// toast. This is the wiring GAP-002 was missing.
func TestImportWiring_OpenAcceptApplies(t *testing.T) {
	plan := testImportPlan(t) // 2 recs vs empty catalog → both New, selected by default
	var gotIDs []string
	m := Model{
		view:            viewThread,
		msgThreadMsgs:   []msg.Message{{Kind: "share", ClientUUID: "s1"}},
		importFromShare: fakeImportSeam(plan, &gotIDs),
	}

	nm, _ := m.openImportFromThread()
	m = nm.(Model)
	if m.view != viewImport || m.importPicker == nil {
		t.Fatalf("after 'I': view=%v picker=%v, want viewImport + non-nil picker", m.view, m.importPicker)
	}
	if m.importPrevView != viewThread {
		t.Fatalf("importPrevView=%v, want viewThread", m.importPrevView)
	}

	nm, _ = m.updateImport(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = nm.(Model)
	if m.view != viewThread {
		t.Fatalf("after accept: view=%v, want viewThread (returned)", m.view)
	}
	if m.importPicker != nil {
		t.Fatal("picker not cleared after accept")
	}
	if len(gotIDs) != 2 {
		t.Fatalf("apply called with %v, want both rec ids", gotIDs)
	}
	if m.msgToast != "imported test" {
		t.Fatalf("toast=%q, want the apply summary", m.msgToast)
	}
}

// TestImportWiring_Cancel: esc dismisses the picker without touching the apply path.
func TestImportWiring_Cancel(t *testing.T) {
	var gotIDs []string
	m := Model{
		view:            viewThread,
		msgThreadMsgs:   []msg.Message{{Kind: "share"}},
		importFromShare: fakeImportSeam(testImportPlan(t), &gotIDs),
	}
	nm, _ := m.openImportFromThread()
	m = nm.(Model)
	nm, _ = m.updateImport(tea.KeyPressMsg{Code: tea.KeyEsc})
	m = nm.(Model)
	if m.view != viewThread || m.importPicker != nil {
		t.Fatalf("after esc: view=%v picker=%v, want viewThread + nil", m.view, m.importPicker)
	}
	if gotIDs != nil {
		t.Fatalf("apply called on cancel with %v, want none", gotIDs)
	}
	if m.msgToast != "import cancelled" {
		t.Fatalf("toast=%q, want 'import cancelled'", m.msgToast)
	}
}

// TestImportWiring_InertAndEmpty: a nil seam (tests / no social) and a share-less
// thread both leave the view unchanged with an honest toast — never a crash.
func TestImportWiring_InertAndEmpty(t *testing.T) {
	// nil seam ⇒ no-op.
	m := Model{view: viewThread, msgThreadMsgs: []msg.Message{{Kind: "share"}}}
	nm, _ := m.openImportFromThread()
	m = nm.(Model)
	if m.view != viewThread || m.importPicker != nil {
		t.Fatal("nil seam should not open the picker")
	}

	// wired seam but no share in the thread ⇒ view stays, honest toast.
	var ids []string
	m2 := Model{
		view:            viewThread,
		msgThreadMsgs:   []msg.Message{{Kind: "chat"}},
		importFromShare: fakeImportSeam(testImportPlan(t), &ids),
	}
	nm2, _ := m2.openImportFromThread()
	m2 = nm2.(Model)
	if m2.view != viewThread || m2.importPicker != nil {
		t.Fatal("no share ⇒ view must stay viewThread with no picker")
	}
}
