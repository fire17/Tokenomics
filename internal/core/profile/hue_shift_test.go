package profile

import (
	"strings"
	"testing"
)

// #9: Profile.HueShift survives a JSON round-trip and serializes under the
// "hue_shift" key; the default (0) is omitted (omitempty) so an un-shifted profile
// stays byte-clean.
func TestHueShift_RoundTripAndOmitEmpty(t *testing.T) {
	in := sample()
	in.HueShift = 120

	data, err := in.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"hue_shift": 120`) {
		t.Fatalf("expected hue_shift:120 in the JSON, got:\n%s", data)
	}
	out, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if out.HueShift != 120 {
		t.Errorf("round-trip HueShift = %v, want 120", out.HueShift)
	}

	// The default 0 is omitted (omitempty), so a reset profile carries no hue key.
	zero := sample()
	zdata, err := zero.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(zdata), "hue_shift") {
		t.Errorf("0° HueShift should be omitted from JSON, got:\n%s", zdata)
	}
}
