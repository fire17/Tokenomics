package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// spaCheckFiles are the node-executed logic checks for the W-SPA-ROLLOUT + UX
// polish layer. Each imports a PRODUCTION web/src module (not a copy) and is
// compiled with the same esbuild toolchain the SPA build uses, then run under
// node — the browser-independent evidence for the rollout/i18n/live/floor/
// palette behavior. Each asserts and exits non-zero on failure.
var spaCheckFiles = map[string]string{
	// VAL-ROLLOUT-001..005: progression read-not-assumed, rail fill + halt,
	// pre-aggregated histogram + drift.
	"rollout": "../../web/test/rollout_check.ts",
	// VAL-UI-007/008: t() catalog swap + fallback; Intl.* number/date/currency.
	"i18n": "../../web/test/i18n_check.ts",
	// VAL-UI-002: coalesced/throttled aria-live; immediate assertive freeze.
	"live": "../../web/test/live_check.ts",
	// VAL-UI-010: supported-browser floor → single upgrade notice.
	"browserfloor": "../../web/test/browserfloor_check.ts",
	// VAL-UI-003: contrast floors hold in both themes (build fails on violation).
	"palette": "../../web/test/palette_check.ts",
}

func TestSPARolloutUXChecks(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not in PATH (required for the SPA logic checks): %v", err)
	}
	for name, rel := range spaCheckFiles {
		name, rel := name, rel
		t.Run(name, func(t *testing.T) {
			entry, err := filepath.Abs(rel)
			if err != nil {
				t.Fatalf("abs entry: %v", err)
			}
			if _, err := os.Stat(entry); err != nil {
				t.Fatalf("%s missing: %v", rel, err)
			}
			out := filepath.Join(t.TempDir(), name+"_check.mjs")
			result := esbuild.Build(esbuild.BuildOptions{
				EntryPoints: []string{entry},
				Outfile:     out,
				Bundle:      true,
				Write:       true,
				Format:      esbuild.FormatESModule,
				Platform:    esbuild.PlatformNode,
				Loader: map[string]esbuild.Loader{
					".ts":  esbuild.LoaderTS,
					".tsx": esbuild.LoaderTSX,
				},
			})
			if len(result.Errors) > 0 {
				t.Fatalf("esbuild %s: %v", name, result.Errors)
			}
			cmd := exec.Command(node, out)
			b, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s check failed:\n%s\nerr: %v", name, b, err)
			}
			t.Logf("node[%s]: %s", name, b)
		})
	}
}

// TestSPANoChartOrFormatLibrary proves VAL-UI-012 (no charting library) and the
// VAL-UI-008 no-formatting-library clause via a dependency + source scan: the
// SPA declares no charting/format/money/date library, and no source module
// imports one. All data-viz marks are hand-rolled SVG and all formatting goes
// through Intl.* (web/src/i18n.ts) — so the bundle carries none of these.
func TestSPANoChartOrFormatLibrary(t *testing.T) {
	// Libraries that must NOT appear as a dependency or an import specifier.
	banned := []string{
		// charting (VAL-UI-012)
		"d3", "chart.js", "chartjs", "recharts", "victory", "nivo", "echarts",
		"highcharts", "plotly", "apexcharts", "visx", "@visx", "uplot", "chartist",
		// number/date/currency formatting (VAL-UI-008 — Intl.* only)
		"moment", "dayjs", "date-fns", "luxon", "numeral", "numbro", "accounting",
		"dinero", "currency.js", "intl-messageformat", "globalize", "@formatjs",
	}

	// 1) package.json declares none of them.
	pkg, err := os.ReadFile("../../web/package.json")
	if err != nil {
		t.Fatalf("read package.json: %v", err)
	}
	pkgStr := string(pkg)
	for _, lib := range banned {
		if strings.Contains(pkgStr, `"`+lib+`"`) {
			t.Errorf("VAL-UI-012/008: package.json declares banned library %q", lib)
		}
	}

	// 2) No src module imports one. Match `from '<lib>'` / `from "<lib>"` and
	//    `import '<lib>'` — the specifiers esbuild would resolve into the bundle.
	importRe := regexp.MustCompile(`(?:from|import)\s+['"]([^'"]+)['"]`)
	srcRoot := "../../web/src"
	err = filepath.Walk(srcRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		ext := filepath.Ext(path)
		if ext != ".ts" && ext != ".tsx" {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range importRe.FindAllStringSubmatch(string(b), -1) {
			spec := m[1]
			// Only bare specifiers (packages) matter; relative paths are ours.
			if strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "/") {
				continue
			}
			base := spec
			for _, lib := range banned {
				if base == lib || strings.HasPrefix(base, lib+"/") {
					t.Errorf("VAL-UI-012/008: %s imports banned library %q", path, lib)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk src: %v", err)
	}
}

// TestSPARolloutViewLocalized proves VAL-UI-007 for the NEW rollout view: it
// routes user-facing copy through t(), not hardcoded display strings. (The scan
// is scoped to the view this task added; pre-existing views are tracked
// separately for migration — see the worker report's Left Undone.)
func TestSPARolloutViewLocalized(t *testing.T) {
	b, err := os.ReadFile("../../web/src/views/rollout.tsx")
	if err != nil {
		t.Fatalf("read rollout.tsx: %v", err)
	}
	src := string(b)
	if !strings.Contains(src, "import { t, fmtNumber } from '../i18n.js'") &&
		!strings.Contains(src, "from '../i18n.js'") {
		t.Fatalf("rollout.tsx must import the i18n seam")
	}
	// The view must actually call t() for copy.
	if strings.Count(src, "t(") < 5 {
		t.Errorf("rollout.tsx routes too little copy through t() (VAL-UI-007)")
	}
	// Guard against a bare JSX text node with real words (a hardcoded string).
	// Heuristic: a >…word word…< run of 2+ ascii words not inside {…}. Flag
	// obvious hardcoded sentences; single tokens/whitespace are allowed.
	badRe := regexp.MustCompile(`>\s*[A-Za-z]{2,}\s+[A-Za-z]{2,}[^<{]*<`)
	if m := badRe.FindString(src); m != "" {
		t.Errorf("VAL-UI-007: rollout.tsx has a hardcoded display string: %q", strings.TrimSpace(m))
	}
}

// bareJSXTextRe flags a JSX text node holding 2+ consecutive ascii words that
// are NOT an interpolation (`{…}`) — i.e. a hardcoded display sentence. Single
// tokens, symbols (—, ·, |), numbers, and `{t('…')}` calls do not match. This
// is the same heuristic the rollout-view guard uses, applied app-wide.
var bareJSXTextRe = regexp.MustCompile(`>\s*[A-Za-z]{2,}\s+[A-Za-z]{2,}[^<{]*<`)

// TestSPAAllViewsLocalized is the app-wide VAL-UI-007 guard: EVERY view under
// web/src/views scans clean of hardcoded multi-word display strings, so a
// regression that hardcodes copy (instead of routing it through t()) fails the
// build. Pre-existing views were migrated to t() lookups against the en catalog
// in web/src/i18n.ts as part of the full-app i18n sweep.
func TestSPAAllViewsLocalized(t *testing.T) {
	viewsDir := "../../web/src/views"
	entries, err := os.ReadDir(viewsDir)
	if err != nil {
		t.Fatalf("read views dir: %v", err)
	}
	scanned := 0
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".tsx" {
			continue
		}
		path := filepath.Join(viewsDir, e.Name())
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		scanned++
		for _, m := range bareJSXTextRe.FindAllString(string(b), -1) {
			t.Errorf("VAL-UI-007: %s has a hardcoded display string: %q", e.Name(), strings.TrimSpace(m))
		}
	}
	if scanned == 0 {
		t.Fatalf("no view .tsx files scanned — glob/path wrong")
	}
	t.Logf("VAL-UI-007: scanned %d view(s) clean of hardcoded copy", scanned)
}

// physicalCSSRe flags physical box-model side properties (margin-left/right,
// padding-left/right) that break under `dir=rtl`. The RTL sweep (VAL-UI-009)
// replaced them all with CSS logical properties (margin/padding-inline-start/
// end, inset-inline-start/end), so a regression reintroducing a physical side
// fails the build.
var physicalCSSRe = regexp.MustCompile(`(?i)(margin|padding)-(left|right)\s*:`)

// TestSPAStylesLogical is the VAL-UI-009 guard: styles.css carries no physical
// margin/padding-left/right, so the layout mirrors correctly under RTL via
// logical properties alone.
func TestSPAStylesLogical(t *testing.T) {
	b, err := os.ReadFile("../../web/src/styles.css")
	if err != nil {
		t.Fatalf("read styles.css: %v", err)
	}
	src := string(b)
	for i, line := range strings.Split(src, "\n") {
		if physicalCSSRe.MatchString(line) {
			t.Errorf("VAL-UI-009: styles.css:%d uses a physical side property (use logical margin/padding-inline-*): %q", i+1, strings.TrimSpace(line))
		}
	}
}
