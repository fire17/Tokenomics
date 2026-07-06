package policy

import (
	"fmt"
	"testing"
)

// VAL-POLICY-016: Verdict is the sole compliance primitive. Exhaustive truth
// table over {required,optional,forbidden} × present ∈ {t,f} × pendingRestart ∈
// {t,f} asserting the exact (desired, compliant) pair:
//
//	required:  desired=true,  compliant = present && !pendingRestart
//	optional:  desired=false, compliant = true
//	forbidden: desired=false, compliant = !present
func TestVerdict_TruthTable(t *testing.T) {
	// Independent oracle (recomputes the spec, not a copy of the implementation).
	oracle := func(state State, present, pending bool) (bool, bool) {
		switch state {
		case StateRequired:
			return true, present && !pending
		case StateOptional:
			return false, true
		case StateForbidden:
			return false, !present
		}
		t.Fatalf("oracle: unexpected state %q", state)
		return false, false
	}

	states := []State{StateRequired, StateOptional, StateForbidden}
	bools := []bool{true, false}
	cases := 0
	for _, st := range states {
		for _, present := range bools {
			for _, pending := range bools {
				name := fmt.Sprintf("%s/present=%v/pending=%v", st, present, pending)
				t.Run(name, func(t *testing.T) {
					gotDesired, gotCompliant := Verdict(st, present, pending)
					wantDesired, wantCompliant := oracle(st, present, pending)
					if gotDesired != wantDesired || gotCompliant != wantCompliant {
						t.Errorf("Verdict(%s,%v,%v) = (desired=%v,compliant=%v); want (%v,%v)",
							st, present, pending, gotDesired, gotCompliant, wantDesired, wantCompliant)
					}
				})
				cases++
			}
		}
	}
	if cases != 12 {
		t.Fatalf("expected 12 truth-table cases (3×2×2), ran %d", cases)
	}

	// Spot-check the three headline rows explicitly (documentation-as-test).
	if d, c := Verdict(StateRequired, true, false); !d || !c {
		t.Errorf("required present not-pending should be desired&compliant; got (%v,%v)", d, c)
	}
	if d, c := Verdict(StateRequired, true, true); !d || c {
		t.Errorf("required present PENDING should be desired but NOT compliant; got (%v,%v)", d, c)
	}
	if d, c := Verdict(StateForbidden, true, false); d || c {
		t.Errorf("forbidden present should be not-desired and NOT compliant; got (%v,%v)", d, c)
	}
	if d, c := Verdict(StateForbidden, false, false); d || !c {
		t.Errorf("forbidden absent should be not-desired and compliant; got (%v,%v)", d, c)
	}
	if d, c := Verdict(StateOptional, false, true); d || !c {
		t.Errorf("optional is always compliant and never desired; got (%v,%v)", d, c)
	}
}
