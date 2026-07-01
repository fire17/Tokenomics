package tui

// bubbletea (the program loop) and bubbles/viewport (scrolling) back the
// dashboard (model.go / run.go). The first-run questionnaire is hand-rolled
// bubbletea (questionnaire.go / qwidgets.go / reorder.go): huh has no reorder
// widget (REORDER-001 needs one) and its async form loop is awkward to drive
// deterministically under teatest, so custom widgets give full keypress control
// for reproducible evidence. huh stays pinned here as a direct dep for possible
// future richer forms; it lives in the presentation layer only — the core never
// imports it (VAL-ARCH-001).
import (
	_ "charm.land/huh/v2"
)
