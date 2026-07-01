package economics

import (
	"math"
	"testing"
)

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestMultiplier_Baseline(t *testing.T) {
	if got := Multiplier(nil, nil); !approx(got, 1.0) {
		t.Errorf("baseline = %v, want 1.0", got)
	}
}

func TestMultiplier_Compounds(t *testing.T) {
	active := []Method{{ID: "a", Multiplier: 2.0}, {ID: "b", Multiplier: 1.5}}
	if got := Multiplier(active, nil); !approx(got, 3.0) {
		t.Errorf("compound = %v, want 3.0", got)
	}
}

func TestMultiplier_NonCompoundingSuppressesWeaker(t *testing.T) {
	active := []Method{{ID: "a", Multiplier: 2.0}, {ID: "b", Multiplier: 1.5}, {ID: "c", Multiplier: 1.2}}
	// a and b overlap → keep only a (2.0); c still compounds → 2.0 * 1.2 = 2.4.
	got := Multiplier(active, []Interaction{{A: "a", B: "b"}})
	if !approx(got, 2.4) {
		t.Errorf("with non-compounding a/b = %v, want 2.4", got)
	}
}

func TestMultiplier_OrderIndependent(t *testing.T) {
	a := []Method{{ID: "x", Multiplier: 1.4}, {ID: "y", Multiplier: 1.6}}
	b := []Method{{ID: "y", Multiplier: 1.6}, {ID: "x", Multiplier: 1.4}}
	if !approx(Multiplier(a, nil), Multiplier(b, nil)) {
		t.Error("multiplier depends on input order")
	}
	// Non-compounding tie resolves deterministically regardless of pair order.
	tie1 := Multiplier([]Method{{ID: "p", Multiplier: 1.5}, {ID: "q", Multiplier: 1.5}}, []Interaction{{A: "p", B: "q"}})
	tie2 := Multiplier([]Method{{ID: "q", Multiplier: 1.5}, {ID: "p", Multiplier: 1.5}}, []Interaction{{A: "q", B: "p"}})
	if !approx(tie1, tie2) || !approx(tie1, 1.5) {
		t.Errorf("tie suppression nondeterministic: %v vs %v (want 1.5)", tie1, tie2)
	}
}

func TestGrade(t *testing.T) {
	cases := []struct {
		score float64
		want  string
	}{{95, "A"}, {90, "A"}, {85, "B"}, {72, "C"}, {60, "D"}, {59.9, "F"}, {0, "F"}}
	for _, c := range cases {
		if got := Grade(c.score, nil); got != c.want {
			t.Errorf("Grade(%v) = %q, want %q", c.score, got, c.want)
		}
	}
	// Custom thresholds are honored.
	if got := Grade(65, map[string]float64{"A": 95, "B": 85, "C": 75, "D": 65}); got != "D" {
		t.Errorf("custom Grade(65) = %q, want D", got)
	}
}
