package install

import (
	"bytes"
	"strings"
	"testing"

	"tokenomics/internal/core/detect"
)

// goodSpec is a minimal valid spec the negative cases mutate.
func goodSpec() InstallSpec {
	return InstallSpec{
		RecID:      "pilot",
		Harness:    "claude",
		Provenance: "authored",
		Summary:    "a pilot",
		Steps: []Step{{
			ID: "one", Kind: KindInstall, Description: "do", Command: "true",
			Effects:    []Effect{{Path: "~/x", Op: OpCreate, Scope: ScopeToolConfig}},
			Idempotent: true,
		}},
		Activation: []detect.Signature{{Kind: detect.SigBinary, Param: "pilot"}},
	}
}

func TestValidate_Good(t *testing.T) {
	if err := goodSpec().Validate(); err != nil {
		t.Fatalf("valid spec rejected: %v", err)
	}
}

func TestValidate_Rejects(t *testing.T) {
	cases := map[string]func(*InstallSpec){
		"bad id":            func(s *InstallSpec) { s.RecID = "Not_A_Slug" },
		"no harness":        func(s *InstallSpec) { s.Harness = "" },
		"bad provenance":    func(s *InstallSpec) { s.Provenance = "trust-me" },
		"no summary":        func(s *InstallSpec) { s.Summary = " " },
		"no steps":          func(s *InstallSpec) { s.Steps = nil },
		"no activation":     func(s *InstallSpec) { s.Activation = nil },
		"bad step id":       func(s *InstallSpec) { s.Steps[0].ID = "One!" },
		"unknown kind":      func(s *InstallSpec) { s.Steps[0].Kind = "magic" },
		"empty command":     func(s *InstallSpec) { s.Steps[0].Command = "" },
		"unknown op":        func(s *InstallSpec) { s.Steps[0].Effects[0].Op = "delete" },
		"unknown scope":     func(s *InstallSpec) { s.Steps[0].Effects[0].Scope = "everywhere" },
		"effect no path":    func(s *InstallSpec) { s.Steps[0].Effects[0].Path = "" },
		"negative timeout":  func(s *InstallSpec) { s.Steps[0].TimeoutSeconds = -1 },
		"requirement blank": func(s *InstallSpec) { s.Requires = []Requirement{{Binary: ""}} },
		"duplicate step id": func(s *InstallSpec) { s.Steps = append(s.Steps, s.Steps[0]) },
		// The resumability contract: a non-idempotent step MUST carry a rollback.
		"non-idempotent without rollback": func(s *InstallSpec) { s.Steps[0].Idempotent = false },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			s := goodSpec()
			mutate(&s)
			if err := s.Validate(); err == nil {
				t.Fatalf("expected rejection for %q, got nil", name)
			}
		})
	}
}

func TestValidate_NonIdempotentWithRollbackPasses(t *testing.T) {
	s := goodSpec()
	s.Steps[0].Idempotent = false
	s.Steps[0].Rollback = "rm -rf ~/x"
	if err := s.Validate(); err != nil {
		t.Fatalf("non-idempotent step WITH rollback rejected: %v", err)
	}
}

// Every shipped pilot spec must pass its own gate.
func TestPilotSpecsValidate(t *testing.T) {
	ids := SpecIDs()
	if len(ids) != 4 {
		t.Fatalf("expected 4 pilot specs, got %d (%v)", len(ids), ids)
	}
	for _, s := range Specs() {
		if err := s.Validate(); err != nil {
			t.Errorf("pilot %q invalid: %v", s.RecID, err)
		}
		if s.Provenance != "authored" {
			t.Errorf("pilot %q claims provenance %q — nothing has been executed, so nothing is verified", s.RecID, s.Provenance)
		}
		// Activation must be the detector's own signatures (no second notion of
		// "installed"), and every pilot must have a verify step.
		want := detect.SignaturesForID(s.RecID)
		if len(s.Activation) != len(want) {
			t.Errorf("pilot %q activation (%d sigs) diverges from detect.SignaturesForID (%d)", s.RecID, len(s.Activation), len(want))
		}
		var hasVerify bool
		for _, st := range s.Steps {
			if st.Kind == KindVerify {
				hasVerify = true
			}
		}
		if !hasVerify {
			t.Errorf("pilot %q has no verify step", s.RecID)
		}
	}
}

// The activation check is detector-backed and read-only: an absent tool is
// reported absent, a present one reports the signature kind that fired.
func TestDetectChecker(t *testing.T) {
	spec, _ := SpecFor("semble")

	absent := DetectChecker{Sources: detect.Sources{
		LookPath:   func(string) (string, bool) { return "", false },
		FileExists: func(string) bool { return false },
		ReadFile:   func(string) ([]byte, error) { return nil, bytes.ErrTooLarge },
	}}
	if active, _ := absent.Active(spec); active {
		t.Error("semble reported active on an empty machine")
	}

	present := DetectChecker{Sources: detect.Sources{
		LookPath:   func(n string) (string, bool) { return "/usr/local/bin/" + n, n == "semble" },
		FileExists: func(string) bool { return false },
		ReadFile:   func(string) ([]byte, error) { return nil, bytes.ErrTooLarge },
	}}
	active, matched := present.Active(spec)
	if !active || matched != string(detect.SigBinary) {
		t.Errorf("semble on PATH: active=%v matched=%q, want true/binary", active, matched)
	}
}

// No spec may declare a harness write outside the allowlisted subtrees
// (P2A-INSTALL-ENGINE.md §4.5) — and none may touch transcripts/logs.
func TestPilotHarnessWritesAreAllowlisted(t *testing.T) {
	allowed := []string{"~/.claude/skills/", "~/.claude.json", "~/.claude/settings.json", "~/.claude/plugins/"}
	for _, s := range Specs() {
		p, err := BuildPlan(s)
		if err != nil {
			t.Fatalf("plan %q: %v", s.RecID, err)
		}
		for _, e := range p.HarnessWrites {
			var ok bool
			for _, a := range allowed {
				if strings.HasPrefix(e.Path, a) {
					ok = true
				}
			}
			if !ok {
				t.Errorf("pilot %q would write non-allowlisted harness path %q", s.RecID, e.Path)
			}
			if strings.Contains(e.Path, "projects") || strings.HasSuffix(e.Path, ".jsonl") {
				t.Errorf("pilot %q would touch harness transcripts (%q) — forbidden", s.RecID, e.Path)
			}
		}
	}
}
