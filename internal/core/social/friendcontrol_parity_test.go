package social

import (
	"bufio"
	"os"
	"path/filepath"
	"testing"
)

// sharedParityGolden is the T2-owned cross-track parity fixture: spine
// (internal/server) freezes the 7 friend-control frames it ingests, and this
// social-side test pins social's OWN json.Marshal(FriendControl) output to the
// SAME bytes. A field rename, key reorder, or type change on EITHER side breaks
// a golden — the discipline RES-2 applied to the friend-control frame
// (VAL-FRIENDSM-007, resolves the long-open VAL-FRIEND-003 social half).
var sharedParityGolden = filepath.Join("..", "..", "server", "testdata", "friend_control_parity.golden")

// TestFriendControl_ParityGolden feeds social's marshaller through the frozen
// fixture spine's ingest interpreter pins against: for each of the 7 lifecycle
// actions social re-marshals to the EXACT fixture line, and the fixture line
// round-trips back to an equal FriendControl. This is the two-sided parity guard
// the spine worker left a seam for ("Social's marshaller must produce these same
// bytes against the SAME fixture when internal/core/social lands").
func TestFriendControl_ParityGolden(t *testing.T) {
	f, err := os.Open(sharedParityGolden)
	if err != nil {
		t.Fatalf("open shared parity fixture %s: %v (the T2-owned spine golden must exist for the parity pin)", sharedParityGolden, err)
	}
	defer f.Close()

	// The fixture order is the canonical lifecycle-action order; social's Actions
	// slice is the single source of that vocabulary (VAL-FRIENDSM-002).
	wantActions := Actions
	sc := bufio.NewScanner(f)
	i := 0
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}
		if i >= len(wantActions) {
			t.Fatalf("fixture has more than %d frames (spine froze extra actions social does not own)", len(wantActions))
		}
		// (a) social's marshaller reproduces the frozen bytes byte-for-byte.
		fc := NewFriendControl(wantActions[i], "dev-b")
		out, err := fc.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != line {
			t.Fatalf("frame %d: social marshals to %s, T2 fixture pins %s (cross-track key/name/order drift)", i, out, line)
		}
		// (b) the frozen bytes round-trip back to the exact FriendControl struct.
		got, err := ParseFriendControl([]byte(line))
		if err != nil {
			t.Fatalf("frame %d: social parse of frozen bytes: %v", i, err)
		}
		want := FriendControl{SchemaVersion: "1", Action: wantActions[i], Peer: "dev-b"}
		if got != want {
			t.Fatalf("frame %d: frozen bytes decoded to %+v, want %+v", i, got, want)
		}
		i++
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if i != len(wantActions) {
		t.Fatalf("fixture holds %d frames, social owns %d actions — parity requires one frame per action", i, len(wantActions))
	}
}
