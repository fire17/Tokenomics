// Package collide is the static COLLISION ENGINE (endgame P2b-2): it answers, without
// running anything, "which recommendations fight each other when installed?"
//
// Two recs collide when they touch the same INSTALL SURFACE — the same harness file,
// the same entry inside a shared config container, the same singleton slot, the same
// binary name on PATH. The engine classifies every pair:
//
//	compatible     — no shared surface; install in any order, in parallel
//	needs-ordering — a SHARED MUTABLE surface both write (e.g. two MCP servers both
//	                 editing ~/.claude.json#mcpServers). They can coexist — but only if
//	                 each does a read-modify-write MERGE, sequentially. A naive
//	                 overwrite, or two installs racing, silently drops one rec.
//	incompatible   — a surface that cannot hold both: the same singleton slot (there is
//	                 exactly one statusLine), the same collection KEY, the same binary
//	                 name, or an authored IncompatibleWith in the catalog.
//
// TWO DISTINCT HAZARDS HIDE UNDER "needs-ordering", and only one of them is a race:
//
//	lost-update race — two concurrent read-modify-writes interleave and one is dropped.
//	  LOCALLY THIS IS ALREADY PREVENTED, and not by anything here: `apply --execute`
//	  holds a per-machine advisory flock (cmd/tokenomics/apply_exec.go:208), so two
//	  tokenomics installs cannot interleave on one box. The race matters where that lock
//	  does not reach: FLEET/REMOTE installs (P3b), and any third-party writer (the user
//	  running `claude mcp add`, or a rec's own installer) — the flock is advisory and
//	  only tokenomics takes it.
//
//	non-merging write — an install that OVERWRITES the shared file instead of merging
//	  into it. No lock helps: serialize such a writer perfectly and the second install
//	  still destroys the first rec's entry. Ordering does not save you; only merge
//	  semantics do. This hazard is fully live locally, today, and it is what the P2b
//	  coexist case actually tests.
//
// So the verdict is NOT "these recs are incompatible" — it is "these recs share a mutable
// surface, so their installs must be serialized AND must merge". Refusing such a pair
// would block a perfectly good install; the finding is real, the remedy is ordering plus
// read-modify-write.
//
// The output is the P2b sandbox TEST MATRIX: the pairs worth actually installing
// together, ranked. A pair the engine calls compatible needs no pair test; a pair it
// calls needs-ordering is exactly the case a sandbox must prove.
//
// EVIDENCE, TWO GRADES. Surfaces come from two sources and the engine says which:
//
//	declared — from a P2a install.InstallSpec's Effects (the rec states what it writes)
//	inferred — from the rec's detect.Signature set (what the detector looks for implies
//	           what an install must have written: an mcp signature means an mcpServers
//	           entry, a statusline signature means the statusLine slot)
//
// Inferred surfaces are what make this work TODAY across all 36 recs — only 3 carry an
// authored spec so far. As P2a lands more specs, declared surfaces sharpen the same
// pairs without changing the model. A finding is never presented as declared when it
// was inferred.
//
// stdlib-only over install/detect; core never imports presentation.
package collide

import (
	"fmt"
	"sort"
	"strings"

	"tokenomics/internal/core/detect"
	"tokenomics/internal/core/install"
)

// SurfaceKind is WHAT KIND of thing two recs can contend for. The kind — not the path —
// decides whether sharing it is survivable.
type SurfaceKind string

const (
	// KindPath is a plain file or directory a rec owns outright.
	KindPath SurfaceKind = "path"
	// KindEntry is one named entry inside a shared MERGEABLE container (an mcpServers
	// key, a plugins key, a hooks event). The container is shared; the entry is not.
	// Distinct entries coexist — IF the writer merges instead of overwriting.
	KindEntry SurfaceKind = "entry"
	// KindSingleton is a slot that holds exactly ONE value (settings.json
	// statusLine.command). Two recs claiming it is not an ordering problem; it is a
	// fight, and the loser is silently disabled.
	KindSingleton SurfaceKind = "singleton"
	// KindBinary is a name on PATH. Two recs shipping the same command name shadow
	// each other.
	KindBinary SurfaceKind = "binary"
)

// Origin grades the evidence behind a surface. Never blurred: an inferred collision is
// a strong lead, a declared one is the rec's own word.
const (
	OriginDeclared = "declared" // from an install.InstallSpec Effect
	OriginInferred = "inferred" // from a detect.Signature
)

// Op mirrors the install engine's vocabulary, kept local so this package does not
// force a shape on P2a (and so an inferred surface, which has no spec, still has one).
const (
	OpRead   = "read"
	OpCreate = "create"
	OpModify = "modify"
)

// Surface is one thing one rec touches.
//
// Container is the shared file an entry/singleton lives inside ("~/.claude.json"), and
// Key names the entry within it ("semble"). For a KindPath/KindBinary surface, Container
// is the path/name itself and Key is empty. Slot() is the comparable identity.
type Surface struct {
	RecID     string      `json:"rec_id"`
	Kind      SurfaceKind `json:"kind"`
	Container string      `json:"container"`
	Field     string      `json:"field,omitempty"` // the container's sub-structure: "mcpServers", "statusLine", "hooks"
	Key       string      `json:"key,omitempty"`   // the entry name within Field
	Op        string      `json:"op"`
	Origin    string      `json:"origin"`
}

// Slot is the identity two surfaces are compared on: the CONTENDED thing, ignoring the
// key. Two surfaces with the same Slot touch the same shared structure.
func (s Surface) Slot() string {
	if s.Field == "" {
		return s.Container
	}
	return s.Container + "#" + s.Field
}

// String renders a surface for a human ("~/.claude.json#mcpServers[semble] modify").
func (s Surface) String() string {
	out := s.Slot()
	if s.Key != "" {
		out += "[" + s.Key + "]"
	}
	return out + " " + s.Op
}

// writes reports whether this surface mutates anything (a read never collides).
func (s Surface) writes() bool { return s.Op == OpCreate || s.Op == OpModify }

// opRank orders ops by how STRONG a claim they make on a surface: create > modify > read.
// It exists so that folding several touches of one slot into a single surface can only
// ever ESCALATE the claim. A spec that reads ~/.claude.json in preflight and modifies it
// two steps later writes it — and a fold that kept the read would silently erase a real
// collision. Strength never decreases.
func opRank(op string) int {
	switch op {
	case OpCreate:
		return 2
	case OpModify:
		return 1
	default:
		return 0
	}
}

// strongest returns whichever op makes the bigger claim.
func strongest(a, b string) string {
	if opRank(b) > opRank(a) {
		return b
	}
	return a
}

// Known harness containers and the structures inside them that recs contend for. This
// is the ONE place the engine encodes harness knowledge; everything else is generic.
const (
	claudeJSON     = "~/.claude.json"
	claudeSettings = "~/.claude/settings.json"
	claudePlugins  = "~/.claude/plugins/installed_plugins.json"

	fieldMCPServers = "mcpServers"
	fieldStatusLine = "statusLine"
	fieldHooks      = "hooks"
	fieldPlugins    = "plugins"
)

// containerField maps a harness file to the mergeable structure recs write inside it,
// and whether that structure is a singleton (one value) or a collection (many keys).
var containerField = map[string]struct {
	field     string
	singleton bool
}{
	claudeJSON:     {fieldMCPServers, false},
	claudeSettings: {fieldHooks, false},
	claudePlugins:  {fieldPlugins, false},
}

// SurfacesFromSpec extracts the DECLARED surfaces of a P2a install spec: every effect
// that writes. An effect on a known shared container becomes a KindEntry keyed by the
// rec (the rec's own entry inside it); anything else is a plain KindPath.
//
// This is the seam to P2a. If InstallSpec's shape moves, this function is the only
// thing that changes.
// A spec touches the same slot many times across its steps (preflight READS the config
// the configure step later MODIFIES). Those fold into ONE surface carrying the STRONGEST
// op — folding to anything weaker would erase a real write, and with it a real collision.
func SurfacesFromSpec(spec install.InstallSpec) []Surface {
	var out []Surface
	at := map[string]int{} // slot|key → index in out
	for _, st := range spec.Steps {
		for _, e := range st.Effects {
			s := Surface{RecID: spec.RecID, Kind: KindPath, Container: e.Path, Op: string(e.Op), Origin: OriginDeclared}
			if cf, ok := containerField[e.Path]; ok {
				s.Kind = KindEntry
				s.Field = cf.field
				s.Key = spec.RecID // a rec's entry in a shared container is named for the rec
				if cf.singleton {
					s.Kind = KindSingleton
					s.Key = ""
				}
			}
			k := s.Slot() + "|" + s.Key
			if i, ok := at[k]; ok {
				out[i].Op = strongest(out[i].Op, s.Op)
				continue
			}
			at[k] = len(out)
			out = append(out, s)
		}
	}
	sortSurfaces(out)
	return out
}

// SurfacesFromSignatures infers a rec's install surfaces from what the DETECTOR looks
// for. The inference is sound in one direction, which is the direction that matters: if
// the detector proves a rec installed by finding an mcpServers entry, then installing
// that rec must have written one. Every rec has signatures (detect.SignaturesForID falls
// back to binary-on-PATH), so this covers the whole catalog — including the 33 recs with
// no authored spec yet.
func SurfacesFromSignatures(recID string, sigs []detect.Signature) []Surface {
	var out []Surface
	for _, sig := range sigs {
		s := Surface{RecID: recID, Op: OpModify, Origin: OriginInferred}
		switch sig.Kind {
		case detect.SigMCP:
			// An mcpServers entry in ~/.claude.json: a shared, mergeable map.
			s.Kind, s.Container, s.Field, s.Key = KindEntry, claudeJSON, fieldMCPServers, sig.Param
		case detect.SigStatusline:
			// settings.json statusLine.command holds ONE command. Two claimants fight.
			s.Kind, s.Container, s.Field = KindSingleton, claudeSettings, fieldStatusLine
		case detect.SigSkillDir:
			s.Kind, s.Container, s.Op = KindPath, "~/.claude/skills/"+sig.Param, OpCreate
		case detect.SigCargoBin:
			s.Kind, s.Container, s.Op = KindPath, "~/.cargo/bin/"+sig.Param, OpCreate
		case detect.SigBinary:
			s.Kind, s.Container, s.Op = KindBinary, sig.Param, OpCreate
		default:
			// Unknown signature kind (a newer build): skip it rather than guess. Forward
			// tolerance — an unrecognized kind is not a collision claim.
			continue
		}
		out = append(out, s)
	}
	sortSurfaces(out)
	return out
}

// Rec is one rec as the engine sees it: its surfaces plus the catalog's authored
// incompatibility list (ground truth that outranks anything the engine derives).
type Rec struct {
	ID               string
	Surfaces         []Surface
	IncompatibleWith []string
}

// Verdict is a pair's classification.
type Verdict string

// The three verdicts a contended pair can carry. Compatible means the two recs
// touch no common slot. NeedsOrdering means they share one and can coexist ONLY
// if every writer merges and the installs are serialized — an unproven claim,
// which is why it outranks Incompatible in the sandbox matrix. Incompatible is
// authored ground truth (the catalog declares it) and needs no file analysis.
const (
	Compatible    Verdict = "compatible"
	NeedsOrdering Verdict = "needs-ordering"
	Incompatible  Verdict = "incompatible"
)

// rank orders verdicts by severity so the worst finding on any surface wins the pair.
func rank(v Verdict) int {
	switch v {
	case Incompatible:
		return 2
	case NeedsOrdering:
		return 1
	default:
		return 0
	}
}

// Conflict is one contended surface between two recs, and what it means.
type Conflict struct {
	Slot    string  `json:"slot"`
	Kind    string  `json:"kind"`
	A       Surface `json:"a"`
	B       Surface `json:"b"`
	Verdict Verdict `json:"verdict"`
	Reason  string  `json:"reason"`
	// Origin is the WEAKER of the two surfaces' origins: a conflict is only as
	// well-evidenced as its softest half.
	Origin string `json:"origin"`
}

// Pair is the engine's finding for one rec pair — and one row of the P2b test matrix.
type Pair struct {
	A         string     `json:"a"`
	B         string     `json:"b"`
	Verdict   Verdict    `json:"verdict"`
	Conflicts []Conflict `json:"conflicts,omitempty"`
	// TestPriority ranks this pair for the sandbox matrix: 2 = must test together
	// (needs-ordering: coexistence is claimed but unproven), 1 = must test the REFUSAL
	// (incompatible: prove we block it), 0 = no pair test needed.
	TestPriority int    `json:"test_priority"`
	Reason       string `json:"reason"`
}

// Analyze classifies every pair of recs. Deterministic: recs are compared in sorted-ID
// order and only once per unordered pair (A < B).
func Analyze(recs []Rec) []Pair {
	byID := make(map[string]Rec, len(recs))
	ids := make([]string, 0, len(recs))
	for _, r := range recs {
		byID[r.ID] = r
		ids = append(ids, r.ID)
	}
	sort.Strings(ids)

	var out []Pair
	for i := 0; i < len(ids); i++ {
		for j := i + 1; j < len(ids); j++ {
			p := classifyPair(byID[ids[i]], byID[ids[j]])
			if p.Verdict != Compatible {
				out = append(out, p)
			}
		}
	}
	return out
}

// classifyPair is the whole judgement for one pair: authored incompatibility first
// (it is ground truth), then every shared surface.
func classifyPair(a, b Rec) Pair {
	p := Pair{A: a.ID, B: b.ID, Verdict: Compatible, Reason: "no shared install surface"}

	// The catalog's own word outranks anything derived. It is a claim by a human about
	// the recs' SEMANTICS (overlap, diminishing returns), which no static analysis of
	// file writes could ever see.
	if authoredIncompatible(a, b) {
		p.Verdict = Incompatible
		p.TestPriority = 1
		p.Reason = "catalog declares these incompatible (authored ground truth)"
		return p
	}

	for _, sa := range a.Surfaces {
		for _, sb := range b.Surfaces {
			c, ok := conflict(sa, sb)
			if !ok {
				continue
			}
			p.Conflicts = append(p.Conflicts, c)
			if rank(c.Verdict) > rank(p.Verdict) {
				p.Verdict = c.Verdict
				p.Reason = c.Reason
			}
		}
	}
	switch p.Verdict {
	case NeedsOrdering:
		p.TestPriority = 2 // coexistence is CLAIMED but unproven — the sandbox must prove it
	case Incompatible:
		p.TestPriority = 1 // prove we refuse it
	}
	return p
}

// conflict decides whether two surfaces (from different recs) contend, and how.
func conflict(a, b Surface) (Conflict, bool) {
	if a.Slot() != b.Slot() {
		return Conflict{}, false
	}
	// A read never contends. Two readers, or a reader and a writer, are fine: the
	// engine only cares about writes racing each other.
	if !a.writes() || !b.writes() {
		return Conflict{}, false
	}

	c := Conflict{Slot: a.Slot(), Kind: string(a.Kind), A: a, B: b, Origin: weakerOrigin(a, b)}
	switch {
	case a.Kind == KindSingleton || b.Kind == KindSingleton:
		c.Verdict = Incompatible
		c.Reason = fmt.Sprintf("%s and %s both claim %s, which holds exactly one value — the loser is silently disabled",
			a.RecID, b.RecID, a.Slot())

	case a.Kind == KindBinary && b.Kind == KindBinary:
		c.Verdict = Incompatible
		c.Reason = fmt.Sprintf("%s and %s both install a binary named %q — one shadows the other on PATH",
			a.RecID, b.RecID, a.Container)

	case a.Kind == KindEntry && b.Kind == KindEntry:
		if a.Key != "" && a.Key == b.Key {
			c.Verdict = Incompatible
			c.Reason = fmt.Sprintf("%s and %s both claim the entry %s[%s] — one overwrites the other",
				a.RecID, b.RecID, a.Slot(), a.Key)
			break
		}
		c.Verdict = NeedsOrdering
		c.Reason = fmt.Sprintf("%s and %s both write %s (different entries). They coexist ONLY if each merges "+
			"read-modify-write and the installs are sequential — a naive overwrite or a race drops one",
			a.RecID, b.RecID, a.Slot())

	case a.Op == OpCreate && b.Op == OpCreate:
		c.Verdict = Incompatible
		c.Reason = fmt.Sprintf("%s and %s both CREATE %s — last writer wins, the other rec is broken",
			a.RecID, b.RecID, a.Slot())

	default:
		// create+modify, or modify+modify, on the same plain path: survivable, but the
		// creator must run first and the writers must not race.
		c.Verdict = NeedsOrdering
		c.Reason = fmt.Sprintf("%s and %s both write %s — sequence them (creator first) and merge, never overwrite",
			a.RecID, b.RecID, a.Slot())
	}
	return c, true
}

// weakerOrigin: a conflict is only as well-evidenced as its softest half.
func weakerOrigin(a, b Surface) string {
	if a.Origin == OriginInferred || b.Origin == OriginInferred {
		return OriginInferred
	}
	return OriginDeclared
}

// authoredIncompatible reports whether either rec's catalog IncompatibleWith names the
// other (the relation is treated as symmetric even if only one side declares it).
func authoredIncompatible(a, b Rec) bool {
	for _, id := range a.IncompatibleWith {
		if id == b.ID {
			return true
		}
	}
	for _, id := range b.IncompatibleWith {
		if id == a.ID {
			return true
		}
	}
	return false
}

// Matrix is the P2b hand-off: the pairs a sandbox must actually exercise, worst first.
type Matrix struct {
	Pairs []Pair `json:"pairs"`
	// Counts summarizes by verdict.
	Counts map[Verdict]int `json:"counts"`
}

// TestMatrix ranks the non-compatible pairs for P2b: highest test priority first, then
// declared-evidence conflicts ahead of inferred ones (a rec's own word beats a lead),
// then alphabetically for determinism.
func TestMatrix(pairs []Pair) Matrix {
	ranked := append([]Pair(nil), pairs...)
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].TestPriority != ranked[j].TestPriority {
			return ranked[i].TestPriority > ranked[j].TestPriority
		}
		di, dj := hasDeclared(ranked[i]), hasDeclared(ranked[j])
		if di != dj {
			return di
		}
		if ranked[i].A != ranked[j].A {
			return ranked[i].A < ranked[j].A
		}
		return ranked[i].B < ranked[j].B
	})
	counts := map[Verdict]int{}
	for _, p := range ranked {
		counts[p.Verdict]++
	}
	return Matrix{Pairs: ranked, Counts: counts}
}

func hasDeclared(p Pair) bool {
	for _, c := range p.Conflicts {
		if c.Origin == OriginDeclared {
			return true
		}
	}
	return false
}

// sortSurfaces gives a rec's surfaces a deterministic order.
func sortSurfaces(s []Surface) {
	sort.SliceStable(s, func(i, j int) bool {
		if s[i].Slot() != s[j].Slot() {
			return s[i].Slot() < s[j].Slot()
		}
		return s[i].Key < s[j].Key
	})
}

// Describe renders a pair as one human line for the CLI/report.
func Describe(p Pair) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s + %s: %s", p.A, p.B, p.Verdict)
	if len(p.Conflicts) > 0 {
		fmt.Fprintf(&b, " (%s, %s)", p.Conflicts[0].Slot, p.Conflicts[0].Origin)
	}
	return b.String()
}
