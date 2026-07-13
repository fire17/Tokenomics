package detect_test

import (
	"testing"

	"tokenomics/internal/core/detect"
	"tokenomics/internal/core/providers"
)

// methodRuleIDs are the rec IDs detect.Methods() actually evaluates. Keep in step with
// detect.Methods (signatures.go) — a method rec outside this set has no rule and must
// therefore be declared unprobeable, which is exactly what the test below enforces.
var methodRuleIDs = map[string]bool{
	string(detect.MethodPlanArbitrage):    true,
	string(detect.MethodCodexUtilization): true,
	string(detect.MethodAutoCompaction):   true,
}

// TestEveryRecIsProbedOrDeclared is the invariant that closes the fake-probe class for
// good: EVERY shipped rec must either be genuinely probed (a declared signature, or a
// real rule in detect.Methods) or be explicitly declared unprobeable with a reason.
// Falling through both is no longer possible to do silently.
//
// The bug this pins: SignaturesForID used to invent "a binary on PATH named after the
// rec id" for any rec missing from the table. That fabricated probe reported
//   - three of the author's INSTALLED skills (nexus, choreo, progress-report) as ABSENT,
//     because it hunted for binaries by those names instead of the skill dirs they are;
//   - the practice recs (model-auto-select, claude-codex-deferral) as ABSENT, by looking
//     for executables nobody ever intended to exist;
//
// and DetectTool stamped Confidence "high" on every one of those non-answers. An
// unproven absence rendered as a proven one — the same lie as the unprobed-rec gap, but
// wearing a signature, so the Unprobeable flag could not catch it.
//
// A future rec added with neither a probe nor a declaration now FAILS HERE rather than
// quietly claiming the user does not have it.
func TestEveryRecIsProbedOrDeclared(t *testing.T) {
	for _, rec := range providers.DefaultCatalog().List() {
		probed := detect.HasSignatureEntry(rec.ID) || methodRuleIDs[rec.ID]
		_, declared := detect.UnprobeableReason(rec.ID)

		switch {
		case probed && declared:
			t.Errorf("%s: both probed AND declared unprobeable — pick one (a declaration is an admission that no probe exists)", rec.ID)
		case !probed && !declared:
			t.Errorf("%s (category %q): no detection probe and no unprobeable declaration.\n"+
				"Absence is a CLAIM: either add a real signature to signatureTable (or a rule to detect.Methods), "+
				"or declare it in unprobeableTable with the reason no probe can exist. Do not invent a probe.",
				rec.ID, rec.Category)
		}
	}
}

// TestSignaturesForID_InventsNothing pins the deleted fallback. A rec with no declared
// signature must return NO signatures — never a fabricated binary probe named after it,
// which is what let a wrong answer masquerade as a measured one.
func TestSignaturesForID_InventsNothing(t *testing.T) {
	if sigs := detect.SignaturesForID("a-rec-that-does-not-exist"); len(sigs) != 0 {
		t.Fatalf("SignaturesForID fabricated %v for an unknown rec — the id-fallback is back", sigs)
	}
	// And a rec that DOES declare signatures still gets them.
	if sigs := detect.SignaturesForID("ponytail"); len(sigs) == 0 {
		t.Fatal("ponytail lost its declared signature")
	}
}

// TestFire17SkillsAreProbedAsSkillDirs is the regression proof for the three recs the
// fallback was actively lying about. They are skill DIRECTORIES; probing them as
// binaries found nothing and reported them absent while they were installed and running.
func TestFire17SkillsAreProbedAsSkillDirs(t *testing.T) {
	for _, id := range []string{"nexus", "choreo", "progress-report"} {
		sigs := detect.SignaturesForID(id)
		if len(sigs) == 0 {
			t.Errorf("%s: no signature — it would read UNKNOWN when it is a real, findable skill dir", id)
			continue
		}
		for _, s := range sigs {
			if s.Kind == detect.SigBinary {
				t.Errorf("%s: probed as a binary on PATH — no such binary has ever existed; it ships as a skill dir", id)
			}
		}
	}
}

// TestPracticeRecsAreUnprobeableNotAbsent: a workflow habit has no artifact, so there is
// nothing on disk that could prove it present OR absent. The honest answer is UNKNOWN.
func TestPracticeRecsAreUnprobeableNotAbsent(t *testing.T) {
	for _, id := range []string{"model-auto-select", "claude-codex-deferral"} {
		reason, declared := detect.UnprobeableReason(id)
		if !declared {
			t.Errorf("%s: not declared unprobeable — it has no artifact, so any 'absent' verdict is fabricated", id)
			continue
		}
		if reason == "" {
			t.Errorf("%s: declared unprobeable with no reason — the reason IS the honesty", id)
		}
		if detect.HasSignatureEntry(id) {
			t.Errorf("%s: has a signature — what on disk could it possibly match?", id)
		}
	}
}
