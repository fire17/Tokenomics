package collide

import (
	"testing"

	"tokenomics/internal/core/detect"
	"tokenomics/internal/core/install"
	"tokenomics/internal/core/providers"
	"tokenomics/internal/core/snapshot"
)

// shippedCatalog is the REAL 20-rec built-in catalog — the collision cases below are
// findings about the shipped product, not about a fixture.
func shippedCatalog(t *testing.T) []snapshot.CatalogEntry {
	t.Helper()
	cat := providers.DefaultCatalog()
	recs := cat.List()
	if len(recs) == 0 {
		t.Fatal("empty default catalog")
	}
	out := make([]snapshot.CatalogEntry, 0, len(recs))
	for _, r := range recs {
		out = append(out, snapshot.CatalogEntry{
			ID: r.ID, Title: r.Title, Category: r.Category, IncompatibleWith: r.IncompatibleWith,
		})
	}
	return out
}

func findPair(pairs []Pair, a, b string) (Pair, bool) {
	for _, p := range pairs {
		if (p.A == a && p.B == b) || (p.A == b && p.B == a) {
			return p, true
		}
	}
	return Pair{}, false
}

// TestRealCollision_SharedMCPContainer is REAL CASE #1, and the finding this engine
// exists to make: semble and codebase-memory-mcp have DIFFERENT MCP names, so a naive
// "same key?" check sees nothing — but both register their entry in the SAME shared
// container, ~/.claude.json#mcpServers (detect/signatures.go:62,65; semble's authored
// install spec declares the OpModify on ~/.claude.json at specs.go:208,228).
//
// They can coexist — but only if each install does a read-modify-write MERGE and the two
// installs are sequential. A naive overwrite, or two installs racing, silently drops one
// MCP server. That is exactly a pair the P2b sandbox must actually install together.
func TestRealCollision_SharedMCPContainer(t *testing.T) {
	m := AnalyzeCatalog(shippedCatalog(t))

	p, ok := findPair(m.Pairs, "semble", "codebase-memory-mcp")
	if !ok {
		t.Fatalf("semble + codebase-memory-mcp not flagged; pairs = %v", m.Pairs)
	}
	if p.Verdict != NeedsOrdering {
		t.Fatalf("verdict = %q, want %q (shared mergeable container, distinct keys)", p.Verdict, NeedsOrdering)
	}
	if p.TestPriority != 2 {
		t.Fatalf("test priority = %d, want 2 (coexistence claimed but unproven)", p.TestPriority)
	}
	var got *Conflict
	for i := range p.Conflicts {
		if p.Conflicts[i].Slot == "~/.claude.json#mcpServers" {
			got = &p.Conflicts[i]
		}
	}
	if got == nil {
		t.Fatalf("no conflict on ~/.claude.json#mcpServers; conflicts = %+v", p.Conflicts)
	}
	if got.A.Key == got.B.Key {
		t.Fatalf("the two recs must contend via DIFFERENT keys in the same container, got %q/%q", got.A.Key, got.B.Key)
	}
}

// TestRealCollision_AuthoredIncompatibility is REAL CASE #2: the catalog's own
// IncompatibleWith on claude-codex-deferral (providers/catalog.go:341) — it names
// codex-utilization and model-auto-select as pulling the SAME underlying routing lever.
//
// This is a collision no static analysis of file writes could ever see (nothing on disk
// overlaps), which is why authored ground truth outranks everything the engine derives.
// It is also asymmetric in the source: only one side declares it. The engine treats it as
// symmetric, matching how the compounding engine consumes the interaction table.
func TestRealCollision_AuthoredIncompatibility(t *testing.T) {
	m := AnalyzeCatalog(shippedCatalog(t))

	for _, other := range []string{"codex-utilization", "model-auto-select"} {
		p, ok := findPair(m.Pairs, "claude-codex-deferral", other)
		if !ok {
			t.Fatalf("claude-codex-deferral + %s not flagged (authored IncompatibleWith)", other)
		}
		if p.Verdict != Incompatible {
			t.Fatalf("%s: verdict = %q, want %q", other, p.Verdict, Incompatible)
		}
		if p.TestPriority != 1 {
			t.Fatalf("%s: test priority = %d, want 1 (prove the refusal)", other, p.TestPriority)
		}
	}
	// Symmetry: the relation is declared on ONE side only in the catalog. Reversing the
	// argument order must not change the verdict.
	fwd := classifyPair(
		Rec{ID: "claude-codex-deferral", IncompatibleWith: []string{"codex-utilization"}},
		Rec{ID: "codex-utilization"})
	rev := classifyPair(
		Rec{ID: "codex-utilization"},
		Rec{ID: "claude-codex-deferral", IncompatibleWith: []string{"codex-utilization"}})
	if fwd.Verdict != Incompatible || rev.Verdict != Incompatible {
		t.Fatalf("authored incompatibility must be symmetric: fwd=%q rev=%q", fwd.Verdict, rev.Verdict)
	}
}

// TestNoFalsePositives: recs that share nothing must not be flagged. ponytail and caveman
// are both Claude skills but own DIFFERENT skill dirs — the engine must not call "both
// write under ~/.claude/skills" a collision, or every skill rec would fight every other.
func TestNoFalsePositives(t *testing.T) {
	m := AnalyzeCatalog(shippedCatalog(t))
	if p, ok := findPair(m.Pairs, "ponytail", "caveman"); ok {
		t.Fatalf("ponytail + caveman must not collide (distinct skill dirs), got %q: %+v", p.Verdict, p.Conflicts)
	}
	if p, ok := findPair(m.Pairs, "cship", "headroom"); ok {
		t.Fatalf("cship + headroom must not collide, got %q: %+v", p.Verdict, p.Conflicts)
	}
	// Only genuinely-contended pairs make the matrix at all.
	for _, p := range m.Pairs {
		if p.Verdict == Compatible {
			t.Fatalf("a compatible pair leaked into the matrix: %+v", p)
		}
	}
}

// TestSingletonSlotIsExclusive: the statusLine slot in settings.json holds exactly ONE
// command. cship claims it today (signatures.go:55) and is the only claimant — so a
// second claimant is synthesized here to prove the rule fires. This is the case that must
// NOT be classified as "needs-ordering": there is no order that makes two statuslines work.
func TestSingletonSlotIsExclusive(t *testing.T) {
	a := Rec{ID: "cship", Surfaces: SurfacesFromSignatures("cship", detect.SignaturesForID("cship"))}
	b := Rec{ID: "rival-statusline", Surfaces: SurfacesFromSignatures("rival-statusline",
		[]detect.Signature{{Kind: detect.SigStatusline, Param: "rival"}})}

	p := classifyPair(a, b)
	if p.Verdict != Incompatible {
		t.Fatalf("two statusline claimants: verdict = %q, want %q (one slot, one value)", p.Verdict, Incompatible)
	}
	if len(p.Conflicts) == 0 || p.Conflicts[0].Slot != "~/.claude/settings.json#statusLine" {
		t.Fatalf("expected a statusLine conflict, got %+v", p.Conflicts)
	}
}

// TestBinaryNameShadowing: two recs shipping the same command name shadow each other on
// PATH — one binary name is a singleton slot, and the loser is silently unreachable.
//
// This used to lean on detect's id-fallback ("a rec with no signature is probed as a
// binary named after its id") to conjure the second claimant's surface. That fallback is
// gone — it was fabricating probes for recs that ship no binary at all — so the rival's
// binary signature is DECLARED here, which is the only way a real rec could claim that
// name now. The hazard is unchanged and live: no-mistakes-pipeline already declares the
// command name "no-mistakes" (signatures.go), so any authored rec taking that name
// collides with it.
func TestBinaryNameShadowing(t *testing.T) {
	a := Rec{ID: "no-mistakes-pipeline", Surfaces: SurfacesFromSignatures("no-mistakes-pipeline",
		detect.SignaturesForID("no-mistakes-pipeline"))}
	rival := []detect.Signature{{Kind: detect.SigBinary, Param: "no-mistakes"}}
	b := Rec{ID: "authored-no-mistakes", Surfaces: SurfacesFromSignatures("authored-no-mistakes", rival)}

	p := classifyPair(a, b)
	if p.Verdict != Incompatible {
		t.Fatalf("same binary name: verdict = %q, want %q", p.Verdict, Incompatible)
	}
}

// TestDeclaredBeatsInferred: when P2a lands a spec for a rec, its DECLARED effects must
// win over the inferred ones for the same slot — and a conflict is only ever as strong as
// its weaker half.
func TestDeclaredBeatsInferred(t *testing.T) {
	spec, ok := install.SpecFor("semble")
	if !ok {
		t.Skip("semble has no authored install spec (P2a still landing) — inferred surfaces stand alone")
	}
	surfaces := SurfacesFromSpec(spec)
	var found bool
	for _, s := range surfaces {
		if s.Slot() == "~/.claude.json#mcpServers" && s.Origin == OriginDeclared {
			found = true
		}
	}
	if !found {
		t.Fatalf("semble's spec declares an ~/.claude.json write; expected a declared mcpServers surface, got %+v", surfaces)
	}

	// Evidence grading: declared+inferred → the conflict is reported as inferred (weakest
	// half), never laundered up to declared.
	d := Surface{RecID: "a", Kind: KindEntry, Container: claudeJSON, Field: fieldMCPServers, Key: "a", Op: OpModify, Origin: OriginDeclared}
	i := Surface{RecID: "b", Kind: KindEntry, Container: claudeJSON, Field: fieldMCPServers, Key: "b", Op: OpModify, Origin: OriginInferred}
	c, contends := conflict(d, i)
	if !contends {
		t.Fatal("two mcpServers entries must contend")
	}
	if c.Origin != OriginInferred {
		t.Fatalf("conflict origin = %q, want %q (as weak as its softest half)", c.Origin, OriginInferred)
	}
}

// TestReadsNeverCollide: a rec that only READS a shared file does not contend with one
// that writes it. Every spec preflights by reading the harness config; if reads collided,
// every MCP rec would fight every other rec that so much as looks at ~/.claude.json.
func TestReadsNeverCollide(t *testing.T) {
	r := Surface{RecID: "reader", Kind: KindEntry, Container: claudeJSON, Field: fieldMCPServers, Key: "reader", Op: OpRead, Origin: OriginDeclared}
	w := Surface{RecID: "writer", Kind: KindEntry, Container: claudeJSON, Field: fieldMCPServers, Key: "writer", Op: OpModify, Origin: OriginDeclared}
	if _, contends := conflict(r, w); contends {
		t.Fatal("a read must never collide with a write")
	}
	if _, contends := conflict(r, r); contends {
		t.Fatal("two reads must never collide")
	}
}

// TestMatrixRanking: the sandbox matrix leads with what most needs proving —
// needs-ordering pairs (coexistence claimed, unproven) ahead of incompatible ones
// (we only need to prove the refusal), and declared evidence ahead of inferred.
func TestMatrixRanking(t *testing.T) {
	m := AnalyzeCatalog(shippedCatalog(t))
	if len(m.Pairs) < 3 {
		t.Fatalf("expected at least the 3 real pairs from the shipped catalog, got %d: %v", len(m.Pairs), m.Pairs)
	}
	last := 3
	for _, p := range m.Pairs {
		if p.TestPriority > last {
			t.Fatalf("matrix not ranked by test priority: %s+%s (%d) came after a %d", p.A, p.B, p.TestPriority, last)
		}
		last = p.TestPriority
	}
	if m.Counts[NeedsOrdering] < 1 || m.Counts[Incompatible] < 2 {
		t.Fatalf("counts = %v, want ≥1 needs-ordering + ≥2 incompatible from shipped data", m.Counts)
	}
}

// TestForwardTolerance: an unknown signature kind from a newer build is SKIPPED, never
// guessed at — an unrecognized surface is not a collision claim.
func TestForwardTolerance(t *testing.T) {
	got := SurfacesFromSignatures("futurerec", []detect.Signature{
		{Kind: detect.SigKind("quantum-entanglement"), Param: "spooky"},
		{Kind: detect.SigBinary, Param: "futurerec"},
	})
	if len(got) != 1 || got[0].Kind != KindBinary {
		t.Fatalf("unknown signature kind must be skipped, not guessed: %+v", got)
	}
}

// TestDeterminism: same input, same output, every time (byte-stable ordering).
func TestDeterminism(t *testing.T) {
	cat := shippedCatalog(t)
	first := AnalyzeCatalog(cat)
	for i := 0; i < 5; i++ {
		again := AnalyzeCatalog(cat)
		if len(again.Pairs) != len(first.Pairs) {
			t.Fatalf("run %d: pair count changed %d → %d", i, len(first.Pairs), len(again.Pairs))
		}
		for j := range first.Pairs {
			if again.Pairs[j].A != first.Pairs[j].A || again.Pairs[j].B != first.Pairs[j].B {
				t.Fatalf("run %d: pair order changed at %d: %s+%s vs %s+%s", i, j,
					first.Pairs[j].A, first.Pairs[j].B, again.Pairs[j].A, again.Pairs[j].B)
			}
		}
	}
}
