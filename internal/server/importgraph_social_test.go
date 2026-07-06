package server_test

// VAL-FRIEND-002 depguard: spine control-plane packages decode the social-owned
// FriendControl frame with LOCAL MIRROR types and never import
// internal/core/social (mirrors-not-imports, ADR-S16/ADR-20). This guard walks
// the full transitive dependency set of every spine package and fails the test
// run — and thereby the merge gate — on any social edge.

import (
	"os/exec"
	"strings"
	"testing"
)

func TestSpineControlPlaneNeverImportsSocial(t *testing.T) {
	// internal/fleet is listed by the contract but does not exist yet; go list
	// covers the spine packages that do. Add it here the day it lands.
	spine := []string{
		"tokenomics/internal/wire/...",
		"tokenomics/internal/server/...",
		"tokenomics/internal/store/...",
	}
	out, err := exec.Command("go", append([]string{"list", "-deps"}, spine...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps: %v\n%s", err, out)
	}
	for _, dep := range strings.Fields(string(out)) {
		if dep == "tokenomics/internal/core/social" || strings.HasPrefix(dep, "tokenomics/internal/core/social/") {
			t.Fatalf("spine control-plane package transitively imports %s — decode the FriendControl frame with the local mirror instead (VAL-FRIEND-002)", dep)
		}
	}
}
