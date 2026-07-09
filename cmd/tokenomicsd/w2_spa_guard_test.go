package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// W2 SPA regression-lock guards (VAL-SPA-LOADERR-001 / VAL-SPA-CONFIRM-001).
//
// HONEST SCOPE: these pin the landed B1 fix (81dfa51) at the SOURCE-WIRING seam —
// the only seam a Go test can meaningfully hold for TSX without a browser/JS test
// runner. They assert the shared components exist and that the views actually wire
// them; they do NOT execute a render (a real spinner/dialog render is the
// interactive-session browser pass, labelled not skipped). A regression that
// deletes a component or unwires a destructive view flips these red.
//
// UNLANDED (flagged, not pinned): VAL-SPA-LOADERR-001 also names a global
// <ErrorBoundary> in app.tsx — no ErrorBoundary exists in web/src today, so that
// clause is unlanded and intentionally NOT asserted here (escalated to team-lead).

func spaSrc(t *testing.T, rel string) string {
	t.Helper()
	// package dir is <repo>/cmd/tokenomicsd; SPA source is <repo>/web/src.
	p := filepath.Join("..", "..", "web", "src", rel)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return string(b)
}

func mustContain(t *testing.T, name, hay, needle string) {
	t.Helper()
	if !strings.Contains(hay, needle) {
		t.Errorf("%s: missing %q", name, needle)
	}
}

// TestW2_SPA_LoadErrorWiring pins the shared <LoadError onRetry> surface and its
// consumption by the fetch-bearing views, plus that declared loading states
// actually render (R0-1/R0-2). A fetch failure must be a distinct error+retry
// surface, never collapsed into a false-empty.
func TestW2_SPA_LoadErrorWiring(t *testing.T) {
	comp := spaSrc(t, "components/loaderror.tsx")
	mustContain(t, "loaderror.tsx", comp, "export function LoadError")
	mustContain(t, "loaderror.tsx", comp, "onRetry")
	mustContain(t, "loaderror.tsx", comp, `data-action="retry"`) // the retry affordance

	// Every fetch-bearing view renders the shared error surface with a retry.
	for _, v := range []string{"fleet.tsx", "rollout.tsx", "detail.tsx", "usage.tsx", "approvals.tsx"} {
		src := spaSrc(t, "views/"+v)
		mustContain(t, v, src, "import { LoadError }")
		mustContain(t, v, src, "<LoadError")
		mustContain(t, v, src, "onRetry")
	}

	// Declared loading states actually render (R0-1), not just declared in state.
	mustContain(t, "suggestions.tsx", spaSrc(t, "views/suggestions.tsx"), `data-suggestions-loading="1"`)
	mustContain(t, "deploy.tsx", spaSrc(t, "views/deploy.tsx"), `data-deploy-loading="1"`)
}

// TestW2_SPA_ConfirmDialogWiring pins the shared focus-trapped <ConfirmDialog> and
// its use ahead of destructive actions, plus the enroll one-time-secret copy
// affordance + shown-once callout (R0-3/R0-4).
func TestW2_SPA_ConfirmDialogWiring(t *testing.T) {
	comp := spaSrc(t, "components/confirmdialog.tsx")
	mustContain(t, "confirmdialog.tsx", comp, "export function ConfirmDialog")
	mustContain(t, "confirmdialog.tsx", comp, "useFocusTrap") // a11y focus-trap
	mustContain(t, "confirmdialog.tsx", comp, `aria-modal="true"`)

	// Destructive views confirm before firing their endpoint.
	for _, v := range []string{"enroll.tsx", "configs.tsx", "suggestions.tsx", "detail.tsx"} {
		src := spaSrc(t, "views/"+v)
		mustContain(t, v, src, "import { ConfirmDialog }")
		mustContain(t, v, src, "<ConfirmDialog")
	}

	// Enroll one-time secret: copy button + persistent shown-once callout (R0-4).
	enroll := spaSrc(t, "views/enroll.tsx")
	mustContain(t, "enroll.tsx", enroll, `data-action="copy-token"`)
	mustContain(t, "enroll.tsx", enroll, `data-enroll-once="1"`)
	mustContain(t, "enroll.tsx", enroll, "clipboard")
}
