// Package tui is frontend-candidate #1: the Charm v2 terminal renderer. It is
// one frontend behind a clear seam (VAL-ARCH-003) — it consumes ONLY the core
// snapshot type and the standard library, and the core never imports it
// (VAL-ARCH-001). An alternate frontend (Node+Ink, Python+Textual, ...) would
// consume the same snapshot/JSON contract without touching the core.
//
// Rendering is split into pure string builders (this file: banner + panels)
// and an interactive bubbletea program (model.go / run.go). Every number shown
// comes from the snapshot — this frontend computes none of the economics.
package tui
