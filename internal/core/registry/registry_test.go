package registry

import (
	"context"
	"errors"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// Fake providers — interface conformance + a table the registry tests drive.
// ---------------------------------------------------------------------------

// fakeHarness is a minimal HarnessProvider used to exercise the registry seam
// (VAL-ARCH-004): a new harness is added by implementing this interface and
// Register-ing it, never by editing an existing provider.
type fakeHarness struct {
	id     string
	name   string
	det    HarnessDetection
	detErr error
}

func (f fakeHarness) ID() string          { return f.id }
func (f fakeHarness) DisplayName() string { return f.name }
func (f fakeHarness) Detect(ctx context.Context) (HarnessDetection, error) {
	return f.det, f.detErr
}

// compile-time conformance assertions.
var (
	_ HarnessProvider = fakeHarness{}
	_ DataProvider    = fakeData{}
)

type fakeData struct {
	id    string
	name  string
	avail bool
	res   UsageResult
	err   error
}

func (f fakeData) ID() string                         { return f.id }
func (f fakeData) DisplayName() string                { return f.name }
func (f fakeData) Available(ctx context.Context) bool { return f.avail }
func (f fakeData) Usage(ctx context.Context, q Query) (UsageResult, error) {
	return f.res, f.err
}

// ---------------------------------------------------------------------------
// HarnessRegistry
// ---------------------------------------------------------------------------

func TestHarnessRegistry_RegisterGetListLen(t *testing.T) {
	r := NewHarnessRegistry()
	if r.Len() != 0 {
		t.Fatalf("fresh registry Len = %d, want 0", r.Len())
	}

	// Register out of ID order to prove List sorts deterministically.
	for _, p := range []fakeHarness{
		{id: "codex", name: "Codex"},
		{id: "claude", name: "Claude Code"},
	} {
		if err := r.Register(p); err != nil {
			t.Fatalf("Register(%s): %v", p.id, err)
		}
	}
	if r.Len() != 2 {
		t.Fatalf("Len = %d, want 2", r.Len())
	}

	got, ok := r.Get("claude")
	if !ok || got.DisplayName() != "Claude Code" {
		t.Fatalf("Get(claude) = (%v,%v), want the Claude provider", got, ok)
	}
	if _, ok := r.Get("missing"); ok {
		t.Error("Get(missing) reported ok for an unregistered id")
	}

	list := r.List()
	if len(list) != 2 || list[0].ID() != "claude" || list[1].ID() != "codex" {
		t.Fatalf("List not sorted by ID: got %v", []string{list[0].ID(), list[1].ID()})
	}

	// Detect delegates to the provider (interface conformance).
	det, err := got.Detect(context.Background())
	if err != nil || det.Present {
		t.Fatalf("Detect = (%+v,%v), want zero detection, nil err", det, err)
	}
}

func TestHarnessRegistry_RegisterRejects(t *testing.T) {
	r := NewHarnessRegistry()
	if err := r.Register(nil); err == nil {
		t.Error("Register(nil) must error")
	}
	if err := r.Register(fakeHarness{id: ""}); err == nil {
		t.Error("Register with empty ID must error")
	}
	if err := r.Register(fakeHarness{id: "dup"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(fakeHarness{id: "dup"}); err == nil {
		t.Error("duplicate ID must be rejected (never silently shadowed)")
	}
}

func TestHarnessProvider_DetectErrorPropagates(t *testing.T) {
	sentinel := errors.New("detect boom")
	p := fakeHarness{id: "x", detErr: sentinel}
	if _, err := p.Detect(context.Background()); !errors.Is(err, sentinel) {
		t.Errorf("Detect err = %v, want sentinel", err)
	}
}

// ---------------------------------------------------------------------------
// DataRegistry
// ---------------------------------------------------------------------------

func TestDataRegistry_RegisterGetListLen(t *testing.T) {
	r := NewDataRegistry()
	if r.Len() != 0 {
		t.Fatalf("fresh Len = %d, want 0", r.Len())
	}
	for _, p := range []fakeData{
		{id: "native", name: "Native", avail: true},
		{id: "ccusage", name: "ccusage"},
	} {
		if err := r.Register(p); err != nil {
			t.Fatalf("Register(%s): %v", p.id, err)
		}
	}
	if r.Len() != 2 {
		t.Fatalf("Len = %d, want 2", r.Len())
	}
	got, ok := r.Get("native")
	if !ok || !got.Available(context.Background()) {
		t.Fatalf("Get(native) available = %v, want true", ok)
	}
	res, err := got.Usage(context.Background(), Query{Since: time.Now()})
	if err != nil || len(res.Records) != 0 {
		t.Fatalf("Usage = (%+v,%v), want empty result", res, err)
	}
	list := r.List()
	if len(list) != 2 || list[0].ID() != "ccusage" || list[1].ID() != "native" {
		t.Fatalf("List not sorted by ID: got %v", []string{list[0].ID(), list[1].ID()})
	}
}

func TestDataRegistry_RegisterRejects(t *testing.T) {
	r := NewDataRegistry()
	if err := r.Register(nil); err == nil {
		t.Error("Register(nil) must error")
	}
	if err := r.Register(fakeData{id: ""}); err == nil {
		t.Error("empty ID must error")
	}
	if err := r.Register(fakeData{id: "d"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(fakeData{id: "d"}); err == nil {
		t.Error("duplicate data provider ID must be rejected")
	}
}

// ---------------------------------------------------------------------------
// Slugify
// ---------------------------------------------------------------------------

func TestSlugify(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Plan Arbitrage", "plan-arbitrage"},
		{"  Auto Compaction  ", "auto-compaction"},
		{"Codex!!Utilization", "codex-utilization"},
		{"multiple   spaces", "multiple-spaces"},
		{"already-a-slug", "already-a-slug"},
		{"Mixed_CASE 123", "mixed-case-123"},
		{"---leading/trailing---", "leading-trailing"},
		{"", ""},
		{"!!!", ""},
	}
	for _, c := range cases {
		if got := Slugify(c.in); got != c.want {
			t.Errorf("Slugify(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// ---------------------------------------------------------------------------
// Recommendation.NormalizeAuthored / Validate / EffectiveMult
// ---------------------------------------------------------------------------

func TestNormalizeAuthored_FillsDefaults(t *testing.T) {
	r := Recommendation{Title: "My Cool Rec"}
	r.NormalizeAuthored()
	if r.ID != "my-cool-rec" {
		t.Errorf("ID = %q, want my-cool-rec", r.ID)
	}
	if r.Category != "authored" {
		t.Errorf("Category = %q, want authored", r.Category)
	}
	if r.Confidence != "low" {
		t.Errorf("Confidence = %q, want low", r.Confidence)
	}
	if r.Rank != 100 {
		t.Errorf("Rank = %d, want 100", r.Rank)
	}
}

func TestNormalizeAuthored_KeepsAuthorSetValues(t *testing.T) {
	r := Recommendation{ID: "custom", Title: "T", Category: "cat", Confidence: "high", Rank: 5}
	r.NormalizeAuthored()
	if r.ID != "custom" || r.Category != "cat" || r.Confidence != "high" || r.Rank != 5 {
		t.Errorf("NormalizeAuthored overwrote author-set values: %+v", r)
	}
}

func TestRecommendation_Validate(t *testing.T) {
	base := func() Recommendation {
		return Recommendation{ID: "ok-rec", Title: "T", Description: "D", EffectiveMultiplier: 1.5}
	}
	valid := base()
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid rec rejected: %v", err)
	}

	cases := []struct {
		name string
		mut  func(*Recommendation)
	}{
		{"empty id", func(r *Recommendation) { r.ID = "" }},
		{"bad slug id", func(r *Recommendation) { r.ID = "Not A Slug" }},
		{"missing title", func(r *Recommendation) { r.Title = "  " }},
		{"missing description", func(r *Recommendation) { r.Description = "" }},
		{"non-positive multiplier", func(r *Recommendation) { r.EffectiveMultiplier = 0 }},
		{"range min<=0", func(r *Recommendation) { r.MultiplierMin = 0; r.MultiplierMax = 2 }},
		{"range min>max", func(r *Recommendation) { r.MultiplierMin = 3; r.MultiplierMax = 2 }},
		{"point outside band", func(r *Recommendation) { r.MultiplierMin = 2; r.MultiplierMax = 3 }}, // Effective 1.5 < min
		{"bad confidence", func(r *Recommendation) { r.Confidence = "supreme" }},
		{"bad url", func(r *Recommendation) { r.URL = "://\x00bad" }},
	}
	for _, c := range cases {
		r := base()
		c.mut(&r)
		if err := r.Validate(); err == nil {
			t.Errorf("Validate(%s) = nil, want error", c.name)
		}
	}

	// A well-formed range with the point inside it passes; a set valid URL passes.
	ranged := base()
	ranged.MultiplierMin, ranged.MultiplierMax = 1.0, 2.0
	ranged.URL = "https://example.com/docs"
	ranged.Confidence = "medium"
	if err := ranged.Validate(); err != nil {
		t.Errorf("valid ranged+url rec rejected: %v", err)
	}
}

func TestEffectiveMult(t *testing.T) {
	cases := []struct {
		name string
		rec  Recommendation
		want float64
	}{
		{"effective set wins", Recommendation{EffectiveMultiplier: 2.2, TokenMultiplier: 9}, 2.2},
		{"falls back to token", Recommendation{TokenMultiplier: 1.7}, 1.7},
		{"baseline when neither", Recommendation{}, 1.0},
	}
	for _, c := range cases {
		if got := c.rec.EffectiveMult(); got != c.want {
			t.Errorf("%s: EffectiveMult = %v, want %v", c.name, got, c.want)
		}
	}
}

// ---------------------------------------------------------------------------
// CatalogRegistry — Register / Upsert / Get / List / Len
// ---------------------------------------------------------------------------

func TestCatalogRegistry_RegisterUpsertGetListLen(t *testing.T) {
	c := NewCatalogRegistry()
	if c.Len() != 0 {
		t.Fatalf("fresh Len = %d, want 0", c.Len())
	}
	if err := c.Register(Recommendation{ID: ""}); err == nil {
		t.Error("Register with empty ID must error")
	}
	if err := c.Register(Recommendation{ID: "a", Title: "A", Rank: 2}); err != nil {
		t.Fatal(err)
	}
	if err := c.Register(Recommendation{ID: "a", Title: "A2"}); err == nil {
		t.Error("Register duplicate must error")
	}
	// Upsert replaces without error and adds new.
	if err := c.Upsert(Recommendation{ID: "a", Title: "A-updated", Rank: 2}); err != nil {
		t.Fatal(err)
	}
	if err := c.Upsert(Recommendation{ID: "b", Title: "B", Rank: 1}); err != nil {
		t.Fatal(err)
	}
	if err := c.Upsert(Recommendation{ID: ""}); err == nil {
		t.Error("Upsert with empty ID must error")
	}

	got, ok := c.Get("a")
	if !ok || got.Title != "A-updated" {
		t.Fatalf("Get(a).Title = %q, want A-updated (upsert replaced)", got.Title)
	}
	if _, ok := c.Get("missing"); ok {
		t.Error("Get(missing) reported ok")
	}
	if c.Len() != 2 {
		t.Fatalf("Len = %d, want 2", c.Len())
	}

	// List sorts by Rank then ID: b(rank1) before a(rank2).
	list := c.List()
	if len(list) != 2 || list[0].ID != "b" || list[1].ID != "a" {
		t.Fatalf("List order = %v, want [b a] (by rank then id)", []string{list[0].ID, list[1].ID})
	}
}

func TestCatalogRegistry_ListTiebreaksByID(t *testing.T) {
	c := NewCatalogRegistry()
	// Same rank → ID breaks the tie.
	for _, id := range []string{"z", "m", "a"} {
		if err := c.Upsert(Recommendation{ID: id, Title: id, Rank: 5}); err != nil {
			t.Fatal(err)
		}
	}
	list := c.List()
	if list[0].ID != "a" || list[1].ID != "m" || list[2].ID != "z" {
		t.Fatalf("tie-break not by ID: %v", []string{list[0].ID, list[1].ID, list[2].ID})
	}
}
