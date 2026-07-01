package tips

import (
	"strings"
	"testing"
)

func TestTipsNonEmpty(t *testing.T) {
	if len(Tips) == 0 {
		t.Fatal("Tips is empty; expected at least one tip")
	}
}

func TestTipsNoBlankLines(t *testing.T) {
	for i, tip := range Tips {
		if strings.TrimSpace(tip) == "" {
			t.Errorf("Tips[%d] is blank or whitespace-only", i)
		}
		if strings.ContainsAny(tip, "\n\r") {
			t.Errorf("Tips[%d] contains a line break; each tip must be one line: %q", i, tip)
		}
		if tip != strings.TrimSpace(tip) {
			t.Errorf("Tips[%d] has leading/trailing whitespace: %q", i, tip)
		}
	}
}
