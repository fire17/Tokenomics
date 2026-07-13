// Package sandbox is the P2b TEST HARNESS: it turns the collision engine's ranked matrix
// into an EXECUTABLE TEST PLAN — what to install, in what order, what to probe afterwards,
// and what verdict each outcome earns.
//
// It plans; it does not run. Like P2a, every artifact here is provenance "authored":
// written, never executed anywhere. There is no container runtime in this package and no
// I/O of any kind — BuildTestPlan is pure (no exec, no filesystem, no clock, no network).
// The runtime is ADR-E7 and stays fire17-gated; when it lands it implements Runner, and
// nothing in this file changes.
//
// # WHAT P2B ACTUALLY HAS TO PROVE
//
// The collision engine (internal/core/collide) predicts, statically, that two recs contend
// for a surface. A prediction is not a proof. The sandbox is where a prediction becomes a
// fact, and the shape of the proof differs by verdict:
//
//	needs-ordering — the pair is CLAIMED to coexist. That claim is two claims, because
//	                 order matters: A-then-B and B-then-A can fail differently. Each order
//	                 is a separate case, and the assertion that matters is not "did B
//	                 install?" but "is A STILL ACTIVE after B installed?" — because the
//	                 predicted failure is that B's write silently clobbers A's entry in a
//	                 shared file. A harness that only probes the rec it just installed
//	                 would watch the bug happen and report success.
//
//	incompatible   — the pair CANNOT coexist. The proof is a REFUSAL: we assert the
//	                 install engine declines the second install (or that the first rec dies
//	                 if it doesn't). Proving the breakage is as important as proving the
//	                 fix; an unproven "we block this" is just a comment.
//
//	solo           — before any pair means anything, each rec must install cleanly ALONE.
//	                 A pair failure is uninterpretable if the baseline was never taken.
//
// stdlib-only over collide/install/detect/ledger/snapshot. Core imports no presentation.
package sandbox

import (
	"fmt"
	"sort"
	"time"

	"tokenomics/internal/core/collide"
	"tokenomics/internal/core/detect"
	"tokenomics/internal/core/install"
	"tokenomics/internal/core/ledger"
	"tokenomics/internal/core/snapshot"
)

// Provenance marks every artifact this package emits. It is never "verified": a plan that
// has not run has proven nothing, and saying otherwise is the exact dishonesty the whole
// endgame is trying to remove.
const Provenance = "authored"

// CaseKind is what a single sandbox case is trying to establish.
type CaseKind string

const (
	// KindSolo installs one rec into a clean image and proves it activates. The baseline.
	KindSolo CaseKind = "solo"
	// KindCoexist installs two recs in a GIVEN ORDER and proves BOTH are active
	// afterwards. This is the needs-ordering proof, and the second rec's success is
	// the boring half — the first rec still being active is the one that catches a
	// clobbering writer.
	KindCoexist CaseKind = "coexist"
	// KindRefusal attempts an incompatible pair and proves the engine refuses (or that
	// the damage is real and detected).
	KindRefusal CaseKind = "refusal"
)

// Expectation is what a case asserts. It is stated BEFORE the run, so a result can never
// be reinterpreted after the fact to match whatever happened.
type Expectation string

const (
	// ExpectAllActive asserts every rec named in the case is active at the end.
	ExpectAllActive Expectation = "all-active"
	// ExpectRefused asserts the install engine declines the second install.
	ExpectRefused Expectation = "refused"
)

// Probe is one activation check to run after the installs — the SAME detect signatures the
// product uses to answer "is this rec installed?". No second notion of "working" is
// invented here (P2a made the same call, deliberately).
type Probe struct {
	RecID      string             `json:"rec_id"`
	Signatures []detect.Signature `json:"signatures"`
	// MustBeActive is the assertion. For a coexist case, the FIRST rec's probe carries
	// MustBeActive=true — that is the whole point of the case.
	MustBeActive bool `json:"must_be_active"`
	// Why records what a failure of this probe would MEAN, so a red result reads as a
	// finding rather than a puzzle.
	Why string `json:"why"`
}

// Step is one install to perform, identified by the rec and the exact plan hash we intend
// to install from. Pinning the hash is what makes the resulting verification honest: the
// ledger stales a pass whose PlanHash no longer matches, so a run that installed from a
// recipe we have since edited cannot masquerade as current evidence.
type Step struct {
	RecID    string `json:"rec_id"`
	PlanHash string `json:"plan_hash"`
	Order    int    `json:"order"` // 1-based install order within the case
}

// CaseStatus says whether a case can run, and if not, WHY NOT — with the distinction that
// actually matters to a human reading the plan (LANE-P2A's finding against this harness):
//
//	runnable        — every rec in it has an authored install spec; run it
//	spec-missing    — the recs ARE installable artifacts, but nobody has authored the spec
//	                  yet. A real P2a work item, and it will one day be done.
//	not-installable — there is NOTHING TO INSTALL, ever. The rec is a PRACTICE (a `method`
//	                  or `extended` rec: "defer work to Codex workers", "let the model pick
//	                  the model") — a behaviour a human adopts, not an artifact a machine
//	                  places on disk. No spec can exist, so no sandbox case can run.
//
// Collapsing the last two into one "blocked: waiting on a spec" — which this harness did
// until now — asks P2a for something that CANNOT EXIST, and parks it on the board forever
// looking like unfinished work. A backlog item that can never be closed is worse than no
// item: it makes the plan look incomplete when it is, in fact, complete.
type CaseStatus string

// Why a case can or cannot be run. spec-missing is REAL backlog (author the spec);
// not-installable never becomes runnable (a practice rec has no artifact to install),
// and conflating the two parks impossible work on the board forever.
const (
	StatusRunnable       CaseStatus = "runnable"
	StatusSpecMissing    CaseStatus = "spec-missing"
	StatusNotInstallable CaseStatus = "not-installable"
)

// practiceCategories are the rec categories that describe a BEHAVIOUR, not an artifact.
// Nothing is installed, so nothing can be install-tested — and an incompatibility between
// two of them is ECONOMIC (they pull the same lever, so counting both double-counts the
// money), enforced by the compounding engine, not by an installer.
var practiceCategories = map[string]bool{
	"method":   true, // plan-arbitrage, codex-utilization, auto-compaction, 0shot-distilation
	"extended": true, // model-auto-select, claude-codex-deferral
}

// Case is one sandbox run: a fresh image, a sequence of installs, then probes.
type Case struct {
	ID       string      `json:"id"`
	Kind     CaseKind    `json:"kind"`
	Recs     []string    `json:"recs"`
	Steps    []Step      `json:"steps"`
	Probes   []Probe     `json:"probes"`
	Expect   Expectation `json:"expect"`
	Priority int         `json:"priority"` // inherited from the collision matrix
	// Rationale is the collision finding that produced this case — the reason a machine
	// is about to spend two minutes on it.
	Rationale string `json:"rationale"`
	// Status and StatusReason are computed when the plan is BUILT, so the plan is
	// self-describing: a consumer reading the JSON knows what can run and why not, without
	// re-deriving it from the install package.
	Status       CaseStatus `json:"status"`
	StatusReason string     `json:"status_reason,omitempty"`
}

// Plan is the whole executable test plan: a pinned base image plus ordered cases.
type Plan struct {
	Image      ImageSpec `json:"image"`
	Cases      []Case    `json:"cases"`
	Provenance string    `json:"provenance"` // always "authored" until a runner earns otherwise
}

// Runner executes a Plan. It does not exist yet — ADR-E7 (a container runtime) is
// fire17-gated. The interface is declared HERE so the plan/execute split is structural:
// this package can never grow an exec call, and the runtime, when it lands, implements
// this and nothing else.
type Runner interface {
	// Run executes one case in a fresh instance of the plan's image and reports what
	// happened. It never mutates the host.
	Run(img ImageSpec, c Case) (Outcome, error)
}

// Outcome is what a runner observed. Active reports, per rec, whether its activation
// probes fired AFTER all installs — the observation that catches a silent clobber.
type Outcome struct {
	CaseID    string          `json:"case_id"`
	Active    map[string]bool `json:"active"`
	Refused   bool            `json:"refused"` // the engine declined an install
	InstallOK map[string]bool `json:"install_ok"`
	// InstalledPlanHash is, per rec, the plan hash the runner ACTUALLY installed from —
	// stamped by the executor at install time (LANE-P2A design §6c), not re-derived.
	//
	// It exists separately from the Case's Step.PlanHash because the two can DIFFER: the
	// step hash is pinned when the plan is BUILT, and a spec can be edited between build
	// and run. What we must record is what actually ran. When a runner does not report it,
	// the planned hash is used and the drift is invisible — which is why a reporting
	// runner is the contract and a silent one is a downgrade.
	InstalledPlanHash map[string]string `json:"installed_plan_hash,omitempty"`
	// Detail is short, human, SECRET-FREE (VAL-SAFETY-001 applies to sandbox output too).
	Detail string `json:"detail,omitempty"`
}

// Verdict grades an Outcome against the Case's stated Expectation.
type Verdict struct {
	CaseID string `json:"case_id"`
	Pass   bool   `json:"pass"`
	Reason string `json:"reason"`
}

// Judge compares what a case ASSERTED against what the runner OBSERVED. It is separate
// from Run on purpose: the thing that decides pass/fail must not be the thing that
// produces the result, or a runner could grade its own homework.
func Judge(c Case, o Outcome) Verdict {
	v := Verdict{CaseID: c.ID}
	switch c.Expect {
	case ExpectRefused:
		if o.Refused {
			v.Pass = true
			v.Reason = "the engine refused the incompatible install, as asserted"
			return v
		}
		v.Reason = "INCOMPATIBLE PAIR WAS NOT REFUSED — the engine allowed an install it should have blocked"
		return v

	case ExpectAllActive:
		for _, p := range c.Probes {
			if !p.MustBeActive {
				continue
			}
			if !o.Active[p.RecID] {
				v.Reason = fmt.Sprintf("%s is NOT active after the run — %s", p.RecID, p.Why)
				return v
			}
		}
		v.Pass = true
		v.Reason = "every rec in the case is active after all installs"
		return v
	}
	v.Reason = "unknown expectation " + string(c.Expect)
	return v
}

// Receipts maps a passing/failing Outcome into the LEDGER's evidence shapes — the whole
// point of the harness. A sandbox run is the only thing in this product that can promote a
// rec to active-tested, and it does so by handing the ledger a Verification stamped with
// the PlanHash it actually installed from (never a recomputed one: see the fingerprint
// namespace contract in ledger).
//
// A FAILING case still produces evidence. "We tried and it broke" is a fact worth keeping.
func Receipts(c Case, o Outcome, v Verdict, now time.Time) ([]ledger.Receipt, []ledger.Verification) {
	stamp := now.UTC().Format(time.RFC3339)
	var receipts []ledger.Receipt
	var verifications []ledger.Verification

	for _, st := range c.Steps {
		ok := o.InstallOK[st.RecID]
		// The hash we ACTUALLY installed from wins over the one the plan pinned. They differ
		// when a spec was edited between plan-build and run; recording the planned hash then
		// would attribute the run to a recipe it never executed.
		hash, drift := installedHash(st, o)
		detail := fmt.Sprintf("sandbox case %s (%s)", c.ID, c.Kind)
		if drift {
			detail += "; PLAN DRIFT: the spec changed between plan and run — recorded the hash actually installed"
		}
		receipts = append(receipts, ledger.Receipt{
			RecID:       st.RecID,
			Method:      "install-engine",
			InstalledAt: stamp,
			OK:          ok,
			PlanHash:    hash,
			Detail:      detail,
		})
	}

	// Only a case that asserts coexistence/solo activation can VERIFY a rec works. A
	// refusal case proves something about the engine, not about the rec, so it records no
	// verification — claiming it did would inflate the ledger with evidence it never earned.
	if c.Expect != ExpectAllActive {
		return receipts, nil
	}
	result := ledger.ResultFail
	if v.Pass {
		result = ledger.ResultPass
	}
	// The verification's Fingerprint is a VERBATIM COPY of the receipt's PlanHash — never a
	// recomputed one. Same namespace by construction: the ledger compares it against the
	// current plan hash and stales the pass the moment the recipe changes, which is exactly
	// the behaviour we want and exactly what a re-derivation at classify time would destroy.
	for _, r := range receipts {
		verifications = append(verifications, ledger.Verification{
			Result:      result,
			Source:      "sandbox",
			At:          stamp,
			Fingerprint: r.PlanHash,
			Detail:      fmt.Sprintf("case %s: %s", c.ID, v.Reason),
		})
	}
	return receipts, verifications
}

// installedHash returns the plan hash to record for a step: what the runner reports it
// ACTUALLY installed from, falling back to the hash the plan pinned when the runner is
// silent. drift reports that the two disagree — the spec was edited between plan and run.
func installedHash(st Step, o Outcome) (hash string, drift bool) {
	actual := o.InstalledPlanHash[st.RecID]
	if actual == "" {
		return st.PlanHash, false
	}
	return actual, actual != st.PlanHash
}

// BuildTestPlan turns a catalog + the collision matrix into the executable plan. Pure:
// same inputs, same plan, byte-stable ordering. It plans ONLY what it can honestly plan —
// a rec with no authored install spec gets no case, because there is nothing to install.
func BuildTestPlan(catalog []snapshot.CatalogEntry, m collide.Matrix, img ImageSpec) Plan {
	plan := Plan{Image: img, Provenance: Provenance}

	// Rec category decides INSTALLABILITY: a practice rec (method/extended) has no artifact,
	// so it can never be install-tested, and saying its case is "waiting on a spec" would
	// park an impossible item on someone's board forever.
	category := make(map[string]string, len(catalog))
	for _, c := range catalog {
		category[c.ID] = c.Category
	}

	// Baselines first: every rec that CAN be installed must prove it installs alone before
	// any pair result means anything.
	for _, id := range install.SpecIDs() {
		p, err := install.PlanFor(id)
		if err != nil {
			continue
		}
		plan.Cases = append(plan.Cases, Case{
			ID:        "solo:" + id,
			Kind:      KindSolo,
			Recs:      []string{id},
			Steps:     []Step{{RecID: id, PlanHash: p.PlanHash, Order: 1}},
			Probes:    []Probe{activationProbe(id, true, "its own install did not activate it — the spec is wrong or the probe is")},
			Expect:    ExpectAllActive,
			Priority:  3, // baselines outrank pair work: an unbaselined pair result is noise
			Rationale: "baseline: prove this rec installs and activates in a clean image, alone",
		})
	}

	// Then the collision matrix, worst first.
	for _, pair := range m.Pairs {
		switch pair.Verdict {
		case collide.NeedsOrdering:
			// BOTH orders. The pair claims coexistence; coexistence is order-dependent, and
			// the failure mode (a clobbered entry in a shared file) only shows up in the
			// rec installed FIRST. One order proves half of nothing.
			plan.Cases = append(
				plan.Cases,
				coexistCase(pair, pair.A, pair.B),
				coexistCase(pair, pair.B, pair.A),
			)
		case collide.Incompatible:
			plan.Cases = append(plan.Cases, refusalCase(pair))
		}
	}

	// Stamp each case with what it can honestly claim about itself.
	for i := range plan.Cases {
		plan.Cases[i].Status, plan.Cases[i].StatusReason = classify(plan.Cases[i], category)
	}
	sortCases(plan.Cases)
	return plan
}

// coexistCase builds "install first, then second, then prove BOTH are still active".
func coexistCase(p collide.Pair, first, second string) Case {
	c := Case{
		ID:       fmt.Sprintf("coexist:%s+%s", first, second),
		Kind:     KindCoexist,
		Recs:     []string{first, second},
		Expect:   ExpectAllActive,
		Priority: p.TestPriority,
		Rationale: fmt.Sprintf("collide says needs-ordering: %s. Install %s, then %s, and prove %s SURVIVED it.",
			p.Reason, first, second, first),
	}
	c.Steps = steps(first, second)
	c.Probes = []Probe{
		// The load-bearing assertion: the FIRST rec must still be active after the second
		// install rewrote the shared file.
		activationProbe(first, true, "the second install clobbered it — a shared-file write that overwrote instead of merging (exactly what collide predicted)"),
		activationProbe(second, true, "the second install did not take effect"),
	}
	return c
}

// refusalCase asserts the engine declines an incompatible pair.
func refusalCase(p collide.Pair) Case {
	first, second := p.A, p.B
	c := Case{
		ID:        fmt.Sprintf("refusal:%s+%s", first, second),
		Kind:      KindRefusal,
		Recs:      []string{first, second},
		Expect:    ExpectRefused,
		Priority:  p.TestPriority,
		Rationale: fmt.Sprintf("collide says incompatible: %s. Prove the engine REFUSES the second install.", p.Reason),
	}
	c.Steps = steps(first, second)
	c.Probes = []Probe{activationProbe(first, false, "the first rec should be untouched by a refused install")}
	return c
}

// steps pins each install to the plan hash we intend to install from. A rec with no
// authored spec yields an empty PlanHash — the case is still emitted (the collision is
// real regardless of whether we can install it yet), and IsExecutable reports it as not
// yet runnable rather than silently dropping a known collision.
func steps(ids ...string) []Step {
	out := make([]Step, 0, len(ids))
	for i, id := range ids {
		var hash string
		if p, err := install.PlanFor(id); err == nil {
			hash = p.PlanHash
		}
		out = append(out, Step{RecID: id, PlanHash: hash, Order: i + 1})
	}
	return out
}

func activationProbe(id string, mustBeActive bool, why string) Probe {
	return Probe{RecID: id, Signatures: detect.SignaturesForID(id), MustBeActive: mustBeActive, Why: why}
}

// classify computes a case's status from the rec categories and the specs that exist. A
// case is only runnable when EVERY rec in it can be installed; the first rec that cannot be
// decides the status, and not-installable outranks spec-missing (a practice rec will never
// gain a spec, so saying "waiting on a spec" about it would be a lie of scheduling).
func classify(c Case, category map[string]string) (CaseStatus, string) {
	for _, st := range c.Steps {
		if practiceCategories[category[st.RecID]] {
			return StatusNotInstallable, fmt.Sprintf(
				"%s is a %s rec — a PRACTICE, not an artifact: there is nothing to install, so no install spec can ever exist and no sandbox case can run. This collision is ECONOMIC (the recs pull the same lever, so counting both double-counts the saving) and is enforced by the compounding engine, not by an installer — the place to prove it is an engine unit test, not a container",
				st.RecID, category[st.RecID],
			)
		}
	}
	for _, st := range c.Steps {
		if st.PlanHash == "" {
			return StatusSpecMissing, fmt.Sprintf(
				"%s is an installable artifact but has no authored install spec yet (install.SpecIDs has %d) — a real P2a work item; the collision is real and cannot be exercised until it lands",
				st.RecID, len(install.SpecIDs()),
			)
		}
	}
	return StatusRunnable, ""
}

// IsExecutable reports whether a case can actually be RUN, and why not when it cannot. A
// case that cannot run stays in the plan, visibly, rather than being dropped so the plan
// can look complete — silent truncation reads as coverage.
func IsExecutable(c Case) (bool, string) {
	return c.Status == StatusRunnable, c.StatusReason
}

// Runnable splits a plan three ways, because the two non-runnable groups mean different
// things and only ONE of them is anybody's work item:
//
//	runnable       — run these
//	specMissing    — P2a authors a spec and they become runnable. Real backlog.
//	notInstallable — nothing to install, ever. NOT backlog. The collision is real but its
//	                 proof lives in an engine test, not in a container.
//
// All three are returned, and they partition the plan exactly (pinned by a test).
func Runnable(p Plan) (runnable, specMissing, notInstallable []Case) {
	for _, c := range p.Cases {
		switch c.Status {
		case StatusRunnable:
			runnable = append(runnable, c)
		case StatusSpecMissing:
			specMissing = append(specMissing, c)
		default:
			notInstallable = append(notInstallable, c)
		}
	}
	return runnable, specMissing, notInstallable
}

// sortCases gives the plan a deterministic, meaningful order: highest priority first
// (baselines, then the pairs whose coexistence is claimed-but-unproven), then by ID.
func sortCases(cs []Case) {
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].Priority != cs[j].Priority {
			return cs[i].Priority > cs[j].Priority
		}
		return cs[i].ID < cs[j].ID
	})
}
