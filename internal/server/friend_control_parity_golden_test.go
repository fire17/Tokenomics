package server

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"tokenomics/internal/core/social"
	"tokenomics/internal/core/testutil/goldentest"
)

// TestFriendControlParityGolden (VAL-GOLDEN-011, RES-FRIEND item 1) is the REAL
// cross-track decode-parity check: for each of the 7 friend actions, social's
// OWN marshaller (social.FriendControl.Marshal) produces the frame bytes, and
// spine's friend-msg ingest interpreter decodes them into its LOCAL mirror
// (friendControl — mirrors-not-imports) with exact field agreement AND a
// byte-identical re-marshal. So a friend mutation carried opaquely in
// Message.Body can never silently no-op or be log+ack'd as unknown due to body
// drift between the two tracks. The accumulated social-marshalled frames are
// frozen at the wire-owned golden path via the single repo helper.
func TestFriendControlParityGolden(t *testing.T) {
	if social.SchemaVersion != friendControlSchemaVersion {
		t.Fatalf("schema drift: social=%q spine=%q", social.SchemaVersion, friendControlSchemaVersion)
	}

	var frames []byte
	for _, action := range social.Actions {
		// social OWNS the marshaller.
		fc := social.NewFriendControl(action, "dev-b")
		socialBytes, err := fc.Marshal()
		if err != nil {
			t.Fatalf("social marshal %q: %v", action, err)
		}

		// spine's ingest interpreter decodes into its local mirror.
		var mirror friendControl
		if err := json.Unmarshal(socialBytes, &mirror); err != nil {
			t.Fatalf("spine decode %q: %v", action, err)
		}
		want := friendControl{SchemaVersion: social.SchemaVersion, Action: string(action), Peer: "dev-b"}
		if mirror != want {
			t.Fatalf("action %q: spine decoded %+v, want %+v (frame drift)", action, mirror, want)
		}

		// The mirror re-marshals to the SAME bytes social produced (both directions).
		mirrorBytes, err := json.Marshal(mirror)
		if err != nil {
			t.Fatalf("spine re-marshal %q: %v", action, err)
		}
		if string(mirrorBytes) != string(socialBytes) {
			t.Fatalf("action %q: spine mirror marshals %s, social produced %s (key/name/order drift)",
				action, mirrorBytes, socialBytes)
		}

		frames = append(frames, socialBytes...)
		frames = append(frames, '\n')
	}

	// The golden is OWNED by the wire testdata tree (VAL-GOLDEN-011 names the
	// path); the producing test lives here to reach BOTH social (marshaller) and
	// the unexported spine mirror (decoder).
	path := filepath.Join("..", "wire", "testdata", "golden", "friend_control_parity.golden")
	goldentest.AssertFile(t, frames, path)
}
