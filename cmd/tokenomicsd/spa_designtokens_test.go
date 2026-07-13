package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestSPADesignTokens is the VAL-DESIGN-TOKENS-001 styles/token audit
// (dossier .deify/revamp-A4-design-spec.md R2-1/R2-3/R2-5 + R1-2/R1-3):
//   - exactly the 4 radius tokens --r-sm/md/lg/pill exist, and outside the
//     home-DNA namespace every border-radius resolves to one of them (or 50%
//     for true circles);
//   - the --sp-1..6 spacing scale exists;
//   - zero type rules < 11px outside .view-home, and the .view-home sub-11px
//     set is FROZEN to the rules that predate the token unification (the
//     aurora+flux home look is preserved verbatim per CLAUDE.md rule 9 — the
//     contract's own home-DNA clause — so those rules are pinned, not grown);
//   - no rgba() borders and no rgba() text color outside .view-home (the one
//     panel/card surface rule);
//   - exactly one token'd left side-stripe util (.accent-rail::before) outside
//     .view-home — no ad-hoc ::before/::after stripe bars (R2-5);
//   - every <table in web/src sits inside a .table-scroll wrapper (R1-2);
//   - the labeled form-field primitive exists and the three surfaces the
//     dossier names as placeholder-as-label (deploy window, configs name,
//     detail chat) carry accessible labels (R1-3).
//
// The IA 4-cluster nav regroup (R1-1) is FIRE17-EYES-gated and deliberately
// NOT asserted here; the browser visual check of the home look is an
// interactive-session step tracked in the node report, not skipped silently.
func TestSPADesignTokens(t *testing.T) {
	// The design system spans the shell sheet AND the per-lazy-view sheets (boards #6
	// and #15 moved view-only rules out of styles.css so they leave first paint). The
	// invariants below are about the RULES, not which file holds them, so scan them
	// all — scanning only styles.css would let a token violation hide in a view sheet.
	css := readRepoFile(t, "web/src/styles.css")
	for _, v := range []string{
		"simulator", "configs", "deploy", "audit", "detail", "skills",
		"fleet", "usage", "enroll", "suggestions", "rollout", "approvals",
	} {
		css += "\n" + readRepoFile(t, "web/src/views/"+v+".css")
	}
	rules := parseCSSRules(stripCSSComments(css))
	if len(rules) < 100 {
		t.Fatalf("SPA CSS parse produced only %d rules — parser or files broken", len(rules))
	}

	isHome := func(sel string) bool { return strings.Contains(sel, ".view-home") }

	t.Run("radius-tokens", func(t *testing.T) {
		want := map[string]bool{"--r-sm": true, "--r-md": true, "--r-lg": true, "--r-pill": true}
		defRe := regexp.MustCompile(`(--r-[a-z0-9-]+)\s*:`)
		defined := map[string]bool{}
		for _, m := range defRe.FindAllStringSubmatch(css, -1) {
			defined[m[1]] = true
		}
		for tok := range want {
			if !defined[tok] {
				t.Errorf("radius token %s not defined", tok)
			}
		}
		for tok := range defined {
			if !want[tok] {
				t.Errorf("extra radius token %s defined — the system is ≤4 tokens (--r-sm/md/lg/pill)", tok)
			}
		}
		okVal := regexp.MustCompile(`^(var\(--r-(sm|md|lg|pill)\)|50%|0)$`)
		for _, r := range rules {
			if isHome(r.sel) {
				continue // home DNA (rule 9): raw radii predate unification, frozen as-is
			}
			for _, d := range r.decls {
				if d.prop != "border-radius" {
					continue
				}
				if !okVal.MatchString(d.val) {
					t.Errorf("non-token border-radius outside home DNA: %q { border-radius: %s }", r.sel, d.val)
				}
			}
		}
	})

	t.Run("spacing-tokens", func(t *testing.T) {
		for i := 1; i <= 6; i++ {
			tok := "--sp-" + strconv.Itoa(i)
			if !strings.Contains(css, tok+":") {
				t.Errorf("spacing token %s not defined", tok)
			}
		}
	})

	t.Run("type-floor", func(t *testing.T) {
		// The home-DNA sub-11px rules that predate the token unification —
		// pinned per rule 9. Anything new below 11px, anywhere, fails.
		frozenHome := map[string]bool{
			".view-home .ring-lbl span": true,
			".view-home .livebadge":     true,
			".view-home .htile-id":      true,
			".view-home .htile-err":     true,
			".view-home .four-pill":     true,
			".view-home .stream-live":   true,
			".view-home .ev2 .tp":       true,
			".view-home .ev2 .ago":      true,
		}
		pxRe := regexp.MustCompile(`(\d+(?:\.\d+)?)px`)
		for _, r := range rules {
			for _, d := range r.decls {
				if d.prop != "font-size" && d.prop != "font" {
					continue
				}
				for _, m := range pxRe.FindAllStringSubmatch(d.val, -1) {
					px, _ := strconv.ParseFloat(m[1], 64)
					if px >= 11 {
						continue
					}
					if isHome(r.sel) && frozenHome[strings.TrimSpace(r.sel)] {
						continue
					}
					t.Errorf("type rule below the 11px floor: %q { %s: %s }", r.sel, d.prop, d.val)
				}
			}
		}
	})

	t.Run("panel-surface", func(t *testing.T) {
		for _, r := range rules {
			if isHome(r.sel) {
				continue
			}
			for _, d := range r.decls {
				if !strings.Contains(d.val, "rgba(") {
					continue
				}
				if strings.HasPrefix(d.prop, "--") { // token definitions may derive rgba values
					continue
				}
				if strings.HasPrefix(d.prop, "border") || d.prop == "outline" {
					t.Errorf("rgba border outside home DNA: %q { %s: %s }", r.sel, d.prop, d.val)
				}
				if d.prop == "color" {
					t.Errorf("rgba (opacity) text color outside home DNA: %q { %s: %s }", r.sel, d.prop, d.val)
				}
			}
		}
	})

	t.Run("accent-rail-is-the-only-stripe", func(t *testing.T) {
		if !strings.Contains(css, ".accent-rail::before") {
			t.Fatal(".accent-rail util missing from the SPA CSS (shell + view sheets)")
		}
		stripeWidth := regexp.MustCompile(`^[2-5]px$`)
		for _, r := range rules {
			if isHome(r.sel) {
				continue // aurora/flux home stripes are their own DNA (rule 9)
			}
			if !strings.Contains(r.sel, "::before") && !strings.Contains(r.sel, "::after") {
				continue
			}
			var top0, bottom0, thin bool
			for _, d := range r.decls {
				switch d.prop {
				case "top":
					top0 = d.val == "0"
				case "bottom":
					bottom0 = d.val == "0"
				case "width":
					thin = stripeWidth.MatchString(d.val)
				}
			}
			if top0 && bottom0 && thin && strings.TrimSpace(r.sel) != ".accent-rail::before" {
				t.Errorf("ad-hoc side-stripe bar outside .accent-rail: %q — use the token'd util (R2-5)", r.sel)
			}
		}
	})

	t.Run("table-scroll", func(t *testing.T) {
		srcRoot := repoPath(t, "web/src")
		err := filepath.Walk(srcRoot, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".tsx") {
				return err
			}
			b, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			lines := strings.Split(string(b), "\n")
			for i, ln := range lines {
				if !strings.Contains(ln, "<table") {
					continue
				}
				wrapped := false
				for j := i - 1; j >= 0 && j >= i-3; j-- {
					if strings.Contains(lines[j], "table-scroll") {
						wrapped = true
						break
					}
				}
				if !wrapped {
					t.Errorf("%s:%d: <table without a .table-scroll wrapper (R1-2)", path, i+1)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("form-field-primitive", func(t *testing.T) {
		if _, err := os.Stat(repoPath(t, "web/src/components/formfield.tsx")); err != nil {
			t.Fatalf("labeled form-field primitive missing: %v", err)
		}
		// The three surfaces the dossier names as placeholder-as-label (R1-3)
		// must carry an accessible label on the flagged control.
		cases := []struct{ file, anchor string }{
			{"web/src/views/deploy.tsx", "data-window-start"},
			{"web/src/views/configs.tsx", "data-config-name"},
			{"web/src/views/detail.tsx", "data-chat-input"},
		}
		for _, c := range cases {
			src := readRepoFile(t, c.file)
			idx := strings.Index(src, c.anchor)
			if idx < 0 {
				t.Errorf("%s: anchor %q not found", c.file, c.anchor)
				continue
			}
			// The element's attribute list surrounds the anchor; a label must
			// appear within the same JSX element (a few hundred bytes).
			lo, hi := idx-400, idx+400
			if lo < 0 {
				lo = 0
			}
			if hi > len(src) {
				hi = len(src)
			}
			window := src[lo:hi]
			if !strings.Contains(window, "aria-label") && !strings.Contains(window, "<label") {
				t.Errorf("%s: %q has no aria-label/<label> — placeholder-as-label (R1-3)", c.file, c.anchor)
			}
		}
	})

	t.Run("home-dna-present", func(t *testing.T) {
		// Cheap static proxy for the home-look clause: the home-DNA stripe and
		// heatboard rules the aurora+flux merge established must still exist.
		for _, sel := range []string{".view-home .apitem::before", ".view-home .htile", ".view-home .ev2::before"} {
			if !strings.Contains(css, sel) {
				t.Errorf("home-DNA rule %q missing — rule 9 look must be preserved", sel)
			}
		}
	})
}

func repoPath(t *testing.T, rel string) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("../..", rel))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func readRepoFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(repoPath(t, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(b)
}

type cssDecl struct{ prop, val string }

type cssRule struct {
	sel   string
	decls []cssDecl
}

func stripCSSComments(s string) string {
	return regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(s, "")
}

// parseCSSRules is a minimal brace-walking CSS reader: it yields every
// selector{...} rule, flattening @media/@supports containers (the inner rules
// are attributed to their own selectors). Good enough for a static audit of a
// hand-maintained stylesheet; not a general CSS parser.
func parseCSSRules(src string) []cssRule {
	var rules []cssRule
	var stack []string // open block headers (selectors or @-headers)
	var buf strings.Builder
	flushDecls := func(sel, body string) {
		if strings.HasPrefix(strings.TrimSpace(sel), "@") || strings.TrimSpace(body) == "" {
			return
		}
		r := cssRule{sel: strings.TrimSpace(sel)}
		for _, part := range strings.Split(body, ";") {
			p, v, ok := strings.Cut(part, ":")
			if !ok {
				continue
			}
			r.decls = append(r.decls, cssDecl{
				prop: strings.ToLower(strings.TrimSpace(p)),
				val:  strings.TrimSpace(v),
			})
		}
		if len(r.decls) > 0 {
			rules = append(rules, r)
		}
	}
	for _, ch := range src {
		switch ch {
		case '{':
			stack = append(stack, buf.String())
			buf.Reset()
		case '}':
			if len(stack) > 0 {
				flushDecls(stack[len(stack)-1], buf.String())
				stack = stack[:len(stack)-1]
			}
			buf.Reset()
		default:
			buf.WriteRune(ch)
		}
	}
	return rules
}
