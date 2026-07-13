package main

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// FRONTEND V2 scaffold guards (FRONTEND-V2-DESIGN.md §5-W0 / §6). These pin the
// serving contract, the per-route CSS + code split, the preview-pill honesty seam,
// the 11px type floor, and i18n-from-first-commit for the v2 app — WITHOUT touching
// the v1 app (its guards read web/src + spa/dist and are unaffected). The dist-
// backed assertions require `go generate ./cmd/tokenomicsd/` to have run.

func v2ServerFS(t *testing.T) fs.FS {
	t.Helper()
	sub, err := fs.Sub(spa2FS, "spa2")
	if err != nil {
		t.Fatalf("sub spa2 fs: %v", err)
	}
	return sub
}

// TestV2Serving proves /v2/ serves the app shell under the strict CSP, serves its
// content-hashed assets, and history-falls-back deep links to the shell — mounted
// under the /v2 prefix, with the v1 app at / untouched.
func TestV2Serving(t *testing.T) {
	h, err := spaHandler(v2ServerFS(t), "/v2")
	if err != nil {
		t.Fatalf("spa2 handler: %v", err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()

	// Shell at the mount root.
	resp, err := http.Get(ts.URL + "/v2/")
	if err != nil {
		t.Fatalf("GET /v2/: %v", err)
	}
	body, _ := readAllClose(resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v2/ = %d, want 200", resp.StatusCode)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); csp != spaCSP {
		t.Errorf("CSP = %q, want the strict spaCSP", csp)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing nosniff on the v2 shell")
	}
	// The shell references only the entry — never a lazy hub chunk (those load on
	// demand via the entry's import()s).
	if !strings.Contains(string(body), "/v2/dist/main.js") {
		t.Error("v2 shell does not reference /v2/dist/main.js")
	}
	for _, leak := range []string{"chunks/", "pulse-", "spend-"} {
		if strings.Contains(string(body), leak) {
			t.Errorf("v2 shell eagerly references %q — hub chunks must load on demand", leak)
		}
	}

	// The entry CSS is served; a deep link history-falls-back to the shell.
	for _, path := range []string{"/v2/dist/main.css", "/v2/dist/main.js"} {
		r, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, r.StatusCode)
		}
	}
	r, err := http.Get(ts.URL + "/v2/spend")
	if err != nil {
		t.Fatalf("GET /v2/spend: %v", err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Errorf("deep link /v2/spend = %d, want 200 (history fallback to shell)", r.StatusCode)
	}
}

// TestV2CodeAndCssSplit proves the reference split is real: the entry is one JS
// output, every hub is its own lazy JS chunk, and every hub ships a standalone CSS
// file off the first-paint path (loaded on navigation by ui/cssloader.ts).
func TestV2CodeAndCssSplit(t *testing.T) {
	sub := v2ServerFS(t)
	var jsOutputs, hubChunks []string
	err := fs.WalkDir(sub, "dist", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if strings.HasSuffix(p, ".js") {
			jsOutputs = append(jsOutputs, p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk dist: %v", err)
	}
	if len(jsOutputs) <= 1 {
		t.Fatalf("v2 produced %d JS outputs, want >1 (entry + hub chunks)", len(jsOutputs))
	}
	hubs := []string{"pulse", "spend", "levers", "rollouts", "fleet", "trust", "org"}
	for _, hub := range hubs {
		// A lazy hub JS chunk exists.
		matches, _ := fs.Glob(sub, "dist/chunks/"+hub+"-*.js")
		if len(matches) == 0 {
			t.Errorf("hub %q did not split into its own JS chunk", hub)
		} else {
			hubChunks = append(hubChunks, matches[0])
		}
		// A standalone per-hub CSS file exists (the CSS split).
		if _, err := fs.Stat(sub, "dist/"+hub+".css"); err != nil {
			t.Errorf("hub %q has no dist/%s.css chunk (per-route CSS split missing)", hub, hub)
		}
	}
	t.Logf("%d JS outputs; hub chunks: %v", len(jsOutputs), hubChunks)
}

// TestV2Honesty pins the preview-pill honesty seam (ADR-E1): the wired registry +
// PreviewPill exist, every hub view uses the shared stub or the pill, and the
// scaffold routes all user copy through t() (VAL-UI-007, no hardcoded UI strings).
func TestV2Honesty(t *testing.T) {
	wired := readRepoFile(t, "web2/src/wired.tsx")
	mustContain(t, "wired.tsx", wired, "export function PreviewPill")
	mustContain(t, "wired.tsx", wired, "export const wired")
	mustContain(t, "wired.tsx", wired, "isLive")

	// The shared stub path is honest: the HubStub primitive renders a PreviewPill.
	mustContain(t, "ui/empty.tsx", readRepoFile(t, "web2/src/ui/empty.tsx"), "PreviewPill")

	// Every hub view exists and is non-trivial. This guard does NOT police another
	// lane's hub content — each hub lane owns its own honesty seam (its own
	// TestV2<Hub>); cross-hub string-policing caused false failures as lanes landed
	// real hubs with differently-shaped preview marking.
	for _, hub := range []string{"spend", "levers", "rollouts", "fleet", "trust", "org"} {
		src := readRepoFile(t, "web2/src/views/"+hub+".tsx")
		if len(strings.TrimSpace(src)) < 40 {
			t.Errorf("%s.tsx is empty/trivial — a hub must render something honest", hub)
		}
	}
	pulse := readRepoFile(t, "web2/src/views/pulse.tsx")
	mustContain(t, "pulse.tsx", pulse, "PreviewPill")
	mustContain(t, "pulse.tsx", pulse, "t(") // copy through the catalog

	// The shell + i18n scaffold routes copy through t() from the first commit.
	for _, f := range []string{"web2/src/shell.tsx", "web2/src/ui/empty.tsx", "web2/src/bar/spine.tsx"} {
		mustContain(t, f, readRepoFile(t, f), "t(")
	}
}

// TestV2TypeFloor proves the 11px type floor holds across all v2 CSS (VAL-UI: the
// v1 design-tokens guard only scans web/src/styles.css; this is the v2 twin).
func TestV2TypeFloor(t *testing.T) {
	root := repoPath(t, "web2/src")
	pxRe := regexp.MustCompile(`font-size\s*:\s*([0-9.]+)px`)
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".css") {
			return err
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		for _, m := range pxRe.FindAllStringSubmatch(string(b), -1) {
			px, _ := strconv.ParseFloat(m[1], 64)
			if px < 11 {
				t.Errorf("%s: font-size %spx is below the 11px floor", filepath.Base(path), m[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestV2Pulse pins the full command deck (FRONTEND-V2-DESIGN.md §2.1): the LIVE
// spend wire + coverage stamp, hand-rolled SVG sparkline (no chart lib), the
// preview-pilled anomaly/NBA/activity surfaces, keyboard-reachable drill/CTA
// actions, and the orchestrated load reveal with a reduced-motion path.
func TestV2Pulse(t *testing.T) {
	// The spend surface is wired LIVE to the real timeseries route.
	wired := readRepoFile(t, "web2/src/wired.tsx")
	mustContain(t, "wired.tsx", wired, `'pulse.spend': 'live'`)
	data := readRepoFile(t, "web2/src/pulse/data.ts")
	mustContain(t, "data.ts", data, "/v1/fleet/usage/timeseries")
	mustContain(t, "data.ts", data, "coverage") // honest freshness stamp
	mustContain(t, "data.ts", data, "kind: 'empty'")
	mustContain(t, "data.ts", data, "kind: 'error'")

	// Sparkline is hand-rolled inline SVG (VAL-UI-012 — no charting library).
	spark := readRepoFile(t, "web2/src/pulse/sparkline.tsx")
	mustContain(t, "sparkline.tsx", spark, "<svg")
	mustContain(t, "sparkline.tsx", spark, "<polyline")

	// Preview honesty on every mock surface + copy through t().
	pulse := readRepoFile(t, "web2/src/views/pulse.tsx")
	for _, surface := range []string{"pulse.anomalies", "pulse.nba", "pulse.activity", "pulse.vitals"} {
		mustContain(t, "pulse.tsx", pulse, `surface="`+surface+`"`)
	}
	// Drill + NBA CTA are real <button>s (keyboard-reachable), not click-divs.
	mustContain(t, "pulse.tsx", pulse, "<button")
	mustContain(t, "pulse.tsx", pulse, "navigate(")

	// P0-1 (flip-wave phase 1): the activity feed is SSE-ONLY. There is no mock
	// fallback, so flipping 'pulse.activity' to 'live' can never promote invented
	// rows to unmarked fact — PreviewPill returns null on a live surface
	// (wired.tsx:72), and a fallback feed would then render UNPILLED.
	// An empty channel renders the empty state; it does not invent.
	for _, banned := range []string{"recentActivity", "mac-studio-07", "ring-1 → 12 devices"} {
		if strings.Contains(data, banned) {
			t.Errorf("pulse/data.ts reintroduced a fabricated activity feed (%q) — the activity panel is SSE-only; seed it from GET /v1/activity, never from a fixture", banned)
		}
		if strings.Contains(pulse, banned) {
			t.Errorf("views/pulse.tsx renders a fabricated activity fallback (%q) — a silent SSE channel must render the empty state", banned)
		}
	}
	// The feed reads the live signal directly (no `live ? liveEvents : mock` ternary).
	mustContain(t, "pulse.tsx", pulse, "const rows = liveEvents.value")

	// The orchestrated reveal + a reduced-motion path exist.
	css := readRepoFile(t, "web2/src/views/pulse.css")
	mustContain(t, "pulse.css", css, ".reveal")
	tokens := readRepoFile(t, "web2/src/styles/tokens.css")
	mustContain(t, "tokens.css", tokens, "prefers-reduced-motion")
}

// TestV2NoBannedLibs proves the v2 app ships no charting/formatting library
// (VAL-UI-012 / VAL-UI-008) — all data-viz is hand-rolled SVG, all formatting is
// Intl.* reused from v1. The v1 scan covers web/src; this is the web2 twin.
func TestV2NoBannedLibs(t *testing.T) {
	banned := []string{
		"d3", "chart.js", "chartjs", "recharts", "victory", "nivo", "echarts",
		"highcharts", "plotly", "apexcharts", "visx", "uplot", "chartist",
		"moment", "dayjs", "date-fns", "luxon", "numeral", "numbro", "accounting",
	}
	importRe := regexp.MustCompile(`(?:from|import)\s+['"]([^'"]+)['"]`)
	root := repoPath(t, "web2/src")
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		if !strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx") {
			return nil
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		for _, m := range importRe.FindAllStringSubmatch(string(b), -1) {
			spec := m[1]
			for _, lib := range banned {
				if spec == lib || strings.HasPrefix(spec, lib+"/") {
					t.Errorf("%s imports banned library %q (VAL-UI-012/008)", filepath.Base(path), spec)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestV2Spend pins the Spend hub (FRONTEND-V2-DESIGN.md §2.2): reuse of the W1 kit
// charts (no re-rolled SVG), the live tokens/day wire reused from Pulse, the
// accessible time-machine scrubber, its re-flow of the chrome spine, and the
// preview honesty seam on every mock panel.
func TestV2Spend(t *testing.T) {
	spend := readRepoFile(t, "web2/src/views/spend.tsx")
	// Reuses the shared W1 kit charts (ponytail — not a second SVG chart impl).
	for _, sym := range []string{"LineChart", "StackedBars", "Pareto", "StatInstrument", "EmptyState"} {
		mustContain(t, "spend.tsx", spend, sym)
	}
	// The live tokens/day series reuses the Pulse timeseries client (one wire).
	data := readRepoFile(t, "web2/src/spend/data.ts")
	mustContain(t, "spend/data.ts", data, "fetchSpend")
	mustContain(t, "spend/data.ts", data, "/pulse/data.js")

	// The time-machine is a keyboard-complete dual slider.
	scr := readRepoFile(t, "web2/src/spend/scrubber.tsx")
	mustContain(t, "scrubber.tsx", scr, `role="slider"`)
	mustContain(t, "scrubber.tsx", scr, "aria-valuenow")
	mustContain(t, "scrubber.tsx", scr, "onKeyDown")

	// Scrubbing re-flows the persistent chrome spine (store→spine seam). The signal
	// generalized in B2 (spineMix, tagged by source) so Levers can drive it too —
	// the contract pinned here is unchanged: Spend publishes, the spine follows.
	mustContain(t, "store.tsx", readRepoFile(t, "web2/src/store.tsx"), "spineMix")
	mustContain(t, "spine.tsx", readRepoFile(t, "web2/src/bar/spine.tsx"), "spineMix")
	mustContain(t, "spend.tsx", readRepoFile(t, "web2/src/views/spend.tsx"), "spineMix.value = { src: 'spend'")

	// Live series wired live; every mock panel wears a preview pill.
	wired := readRepoFile(t, "web2/src/wired.tsx")
	mustContain(t, "wired.tsx", wired, `'spend.live': 'live'`)
	for _, s := range []string{"spend.perday", "spend.sections", "spend.pareto", "spend.unit"} {
		mustContain(t, "spend.tsx", spend, `surface="`+s+`"`)
	}
	mustContain(t, "spend.tsx", spend, "t(")
}

// TestV2Fleet pins the Fleet hub (FRONTEND-V2-DESIGN.md §2.5): the live roster
// wire (GET /v1/fleet) with distinct states, reuse of the W1 kit Table/Drawer/
// Combobox/Tabs, keyboard-reachable heatboard tiles, and the preview honesty seam
// on the not-yet-wired per-device + enroll surfaces.
func TestV2Fleet(t *testing.T) {
	fleet := readRepoFile(t, "web2/src/views/fleet.tsx")
	for _, sym := range []string{"Table", "Drawer", "Combobox", "Tabs", "Heatboard", "StatInstrument", "EmptyState"} {
		mustContain(t, "fleet.tsx", fleet, sym)
	}
	data := readRepoFile(t, "web2/src/fleet/data.ts")
	mustContain(t, "fleet/data.ts", data, "/v1/fleet")
	mustContain(t, "fleet/data.ts", data, "kind: 'empty'")
	mustContain(t, "fleet/data.ts", data, "kind: 'error'")

	// Heatboard tiles are real <button>s (keyboard + click open the drawer).
	hb := readRepoFile(t, "web2/src/fleet/heatboard.tsx")
	mustContain(t, "heatboard.tsx", hb, "<button")

	// Live roster wired live; every preview seam wears a pill. The bulk + compliance
	// pills now live in the panels those keys OWN (board #20 built them out of the
	// hub file), so follow them there rather than loosening the assertion.
	wired := readRepoFile(t, "web2/src/wired.tsx")
	mustContain(t, "wired.tsx", wired, `'fleet.devices': 'live'`)
	for _, s := range []string{"fleet.trend", "fleet.chat", "fleet.teams", "fleet.enroll"} {
		mustContain(t, "fleet.tsx", fleet, `surface="`+s+`"`)
	}
	mustContain(t, "fleet/bulk.tsx", readRepoFile(t, "web2/src/fleet/bulk.tsx"), `surface="fleet.bulk"`)
	mustContain(t, "fleet/compliance.tsx", readRepoFile(t, "web2/src/fleet/compliance.tsx"), `surface="fleet.compliance"`)
	mustContain(t, "fleet.tsx", fleet, "t(")
}

// TestV2Live pins the ONE shared live SSE channel (FRONTEND-V2-DESIGN.md §4):
// web2/src/live.ts over /v1/fleet/events, consumed by BOTH Fleet and Pulse — no
// duplicate streams, forward-tolerant (unrecognized topics dropped, never faked).
func TestV2Live(t *testing.T) {
	live := readRepoFile(t, "web2/src/live.ts")
	mustContain(t, "live.ts", live, "EventSource")
	mustContain(t, "live.ts", live, "/v1/fleet/events")
	mustContain(t, "live.ts", live, "export function subscribeLive")
	mustContain(t, "pulse.tsx", readRepoFile(t, "web2/src/views/pulse.tsx"), "subscribeLive")
	mustContain(t, "fleet.tsx", readRepoFile(t, "web2/src/views/fleet.tsx"), "subscribeLive")

	// TOPICS is the whole contract: addEventListener binds per NAME, so a server
	// topic absent from this list is INVISIBLE — never received, not merely
	// unstyled (VAL-NOTIF-006 / VAL-CROSS-006). Every listed topic also needs a
	// summarize() case, or it renders the generic "<name> event" placeholder.
	for _, topic := range []string{
		"fleet-tile", "dev-revoked", "fleet-summary", "freeze", "rollout",
		"assignment-changed", "inbox", "chat", "notification",
	} {
		mustContain(t, "live.ts", live, "'"+topic+"'")
		if !strings.Contains(live, "case '"+topic+"':") {
			t.Errorf("live.ts lists SSE topic %q in TOPICS but has no summarize() case — it will render the generic %q placeholder instead of an honest summary", topic, topic+" event")
		}
	}
}

// TestV2I18nCheck runs web2/test/i18n_check.ts under node (VAL-UI-007) — the t()
// catalog swap + fallback proof for the v2 module. Skips if node is absent.
func TestV2I18nCheck(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not in PATH (required for the v2 i18n check): %v", err)
	}
	entry, err := filepath.Abs("../../web2/test/i18n_check.ts")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(entry); err != nil {
		t.Fatalf("web2/test/i18n_check.ts missing: %v", err)
	}
	out := filepath.Join(t.TempDir(), "v2_i18n_check.mjs")
	res := esbuild.Build(esbuild.BuildOptions{
		EntryPoints: []string{entry},
		Outfile:     out,
		Bundle:      true,
		Write:       true,
		Format:      esbuild.FormatESModule,
		Platform:    esbuild.PlatformNode,
		Loader:      map[string]esbuild.Loader{".ts": esbuild.LoaderTS, ".tsx": esbuild.LoaderTSX},
	})
	if len(res.Errors) > 0 {
		t.Fatalf("esbuild v2 i18n check: %v", res.Errors)
	}
	b, err := exec.Command(node, out).CombinedOutput()
	if err != nil {
		t.Fatalf("v2 i18n check failed:\n%s\nerr: %v", b, err)
	}
	t.Logf("node: %s", b)
}

// TestV2KitOffFirstPaint pins the W1 ui-kit split contract: every primitive group
// ships a standalone CSS chunk, NONE of that CSS rides main.css (the first-paint
// path) — it loads on first mount via ui/kitcss.ts — and the /v2/kit gallery is its
// own lazy JS chunk. This is the "kit CSS stays off first paint" invariant.
func TestV2KitOffFirstPaint(t *testing.T) {
	sub := v2ServerFS(t)

	// Each kit CSS group is a real standalone dist chunk.
	for _, group := range []string{"table", "chart", "overlay", "controls", "kit"} {
		if _, err := fs.Stat(sub, "dist/"+group+".css"); err != nil {
			t.Errorf("kit CSS group %q has no dist/%s.css chunk (esbuild entry missing)", group, group)
		}
	}

	// The first-paint sheet carries NO kit component styling — proof the kit never
	// weighs on the shell's first paint (`.kit-` is the kit's class prefix; the
	// unrelated `-webkit-` vendor prefix has no leading dot, so it never matches).
	mainCSS, err := fs.ReadFile(sub, "dist/main.css")
	if err != nil {
		t.Fatalf("read dist/main.css: %v", err)
	}
	if strings.Contains(string(mainCSS), ".kit-") {
		t.Error("main.css contains .kit- rules — kit CSS must load lazily, never on first paint")
	}

	// The gallery route is a lazy JS chunk (loads only when you open /v2/kit).
	if m, _ := fs.Glob(sub, "dist/chunks/kit-*.js"); len(m) == 0 {
		t.Error("no dist/chunks/kit-*.js — the /v2/kit gallery must be a lazy chunk")
	}
}

// TestV2KitContract pins the shared kit surface the hub lanes consume: the barrel
// re-exports the primitives, the lazy-CSS hook reuses the W0 loader, and the demo
// route + kit primitives route their copy through t() (VAL-UI-007 — no hardcoded UI).
func TestV2KitContract(t *testing.T) {
	barrel := readRepoFile(t, "web2/src/ui/kit.ts")
	for _, sym := range []string{"Table", "LineChart", "Sparkline", "StackedBars", "Pareto", "StatInstrument", "CommandPalette", "ToastHost", "NotificationCenter", "Drawer", "Tabs", "SegmentedControl", "Combobox", "DatePicker", "RangePicker", "ProvenancePopover", "EmptyState"} {
		mustContain(t, "kit.ts", barrel, sym)
	}

	// The kit's CSS loader reuses the W0 per-route injector (no second mechanism).
	kitcss := readRepoFile(t, "web2/src/ui/kitcss.ts")
	mustContain(t, "kitcss.ts", kitcss, "loadRouteCss")

	// Copy through t(): the gallery view and the primitives that render their own
	// copy (Table, palette, provenance) never hardcode user-facing strings.
	for _, f := range []string{
		"web2/src/views/kit.tsx", "web2/src/ui/table.tsx",
		"web2/src/ui/palette.tsx", "web2/src/ui/provenance.tsx",
	} {
		mustContain(t, f, readRepoFile(t, f), "t(")
	}
}

// TestV2Trust pins the Trust hub (FRONTEND-V2-DESIGN.md §2.6): the LIVE approvals +
// hash-chained audit wires (by path), the CSRF mutation seam, the tamper-evident
// verify/export, and the PreviewPill honesty seam on every mock surface (ledger,
// receipts, requester-cancel). Copy routes through t(). Owns its honesty pin.
func TestV2Trust(t *testing.T) {
	// LIVE wires by path: approvals list + approve/reject, audit read + NDJSON export.
	live := readRepoFile(t, "web2/src/trust/live.ts")
	for _, s := range []string{"/v1/approvals", "/approve", "/reject", "/v1/audit", "/v1/audit/export", "prev_hash", "entry_hash", "verify"} {
		mustContain(t, "trust/live.ts", live, s)
	}
	// Approve/reject go through the CSRF+Idempotency mutation seam (never a raw POST).
	api := readRepoFile(t, "web2/src/api.ts")
	for _, s := range []string{"apiMutate", "X-CSRF-Token", "Idempotency-Key", "getMe"} {
		mustContain(t, "api.ts", api, s)
	}
	// Audit-as-story renders the chain (verify + export affordances, client CSV).
	audit := readRepoFile(t, "web2/src/trust/audit.tsx")
	for _, s := range []string{"verifyChain", "AUDIT_EXPORT_URL", "downloadCsv"} {
		mustContain(t, "audit.tsx", audit, s)
	}
	// LIVE flips registered; preview surfaces wear the honesty pill.
	wired := readRepoFile(t, "web2/src/wired.tsx")
	for _, s := range []string{`'trust.approvals': 'live'`, `'trust.audit': 'live'`} {
		mustContain(t, "wired.tsx", wired, s)
	}
	// Every mock/preview Trust panel carries a PreviewPill (honesty creed).
	mustContain(t, "ledger.tsx", readRepoFile(t, "web2/src/trust/ledger.tsx"), "PreviewPill")
	mustContain(t, "receipts.tsx", readRepoFile(t, "web2/src/trust/receipts.tsx"), "PreviewPill")
	mustContain(t, "approvals.tsx", readRepoFile(t, "web2/src/trust/approvals.tsx"), "PreviewPill") // requester-cancel
	// Kit reuse + copy through t(). (ToastHost is no longer mounted here — the shell
	// owns the single app-wide instance; TestV2Chrome pins that.)
	trustView := readRepoFile(t, "web2/src/views/trust.tsx")
	for _, s := range []string{"Tabs", "t("} {
		mustContain(t, "trust.tsx", trustView, s)
	}
	// Every selector in the hub CSS is scoped under .view-trust (no cross-hub bleed),
	// and text-bearing accent buttons use the AA-contrast --accent-strong token.
	trustCSS := readRepoFile(t, "web2/src/views/trust.css")
	for _, ln := range strings.Split(trustCSS, "\n") {
		s := strings.TrimSpace(ln)
		if strings.HasPrefix(s, ".") && !strings.HasPrefix(s, ".view-trust") {
			t.Errorf("trust.css: unscoped selector %q — must be under .view-trust", s)
		}
	}
	mustContain(t, "trust.css", trustCSS, "--accent-strong")
}

// TestV2Org pins the Org hub (FRONTEND-V2-DESIGN.md §2.7): the LIVE admin plane
// (listAdmins + role/teams mutations by path), the RBAC matrix mirror (six roles,
// thirteen caps), and the PreviewPill honesty seam on the preview settings cluster
// (SSO / branding / retention / defaults). Copy routes through t().
func TestV2Org(t *testing.T) {
	// LIVE wires by path: listAdmins + setAdminRole + setAdminTeams through apiMutate.
	orgLive := readRepoFile(t, "web2/src/org/live.ts")
	for _, s := range []string{"/v1/admins", "/role", "/teams", "apiMutate"} {
		mustContain(t, "org/live.ts", orgLive, s)
	}
	// The RBAC matrix mirror: six roles, and capabilities the matrix visualizes.
	roles := readRepoFile(t, "web2/src/org/roles.ts")
	for _, s := range []string{"Owner", "Admin", "TeamAdmin", "Approver", "Auditor", "Viewer", "manage_admins", "read_audit", "ROLE_CAPS"} {
		mustContain(t, "org/roles.ts", roles, s)
	}
	// LIVE flip registered.
	mustContain(t, "wired.tsx", readRepoFile(t, "web2/src/wired.tsx"), `'org.admins': 'live'`)
	// The preview settings cluster wears the honesty pill (SSO/branding/retention/defaults).
	mustContain(t, "settings.tsx", readRepoFile(t, "web2/src/org/settings.tsx"), "PreviewPill")
	// Kit reuse + copy through t() in the admin roster.
	admins := readRepoFile(t, "web2/src/org/admins.tsx")
	for _, s := range []string{"Table", "Combobox", "Drawer", "t("} {
		mustContain(t, "admins.tsx", admins, s)
	}
	mustContain(t, "org.tsx", readRepoFile(t, "web2/src/views/org.tsx"), "t(")
	// Branding edits the org's ONE REAL branding record.
	//
	// This assertion used to pin the tenant picker ("the keyboard-correct kit
	// SegmentedControl") — but the thing it was guarding was a FABRICATION: a hardcoded
	// roster of tenants ("Rayzone", "Acme Corp") that existed nowhere but that file. It
	// read as a live multi-tenant control, so an operator could pick a tenant and watch
	// the chip change while the server's actual branding never moved. A guard that pins
	// a lie in place keeps it there, so it is replaced rather than satisfied: branding
	// now round-trips through PUT /v1/org/settings, and no tenant roster may return.
	settings := readRepoFile(t, "web2/src/org/settings.tsx")
	for _, s := range []string{"apiMutate", "'PUT'", "/v1/org/settings"} {
		mustContain(t, "settings.tsx", settings, s)
	}
	for _, invented := range []string{"Acme Corp", "Rayzone", "TENANTS"} {
		if strings.Contains(settings, invented) {
			t.Errorf("settings.tsx: %q is back — branding must come from the server, never from a hardcoded tenant roster", invented)
		}
	}
	// Every selector in the hub CSS is scoped under .view-org (no cross-hub bleed).
	orgCSS := readRepoFile(t, "web2/src/views/org.css")
	for _, ln := range strings.Split(orgCSS, "\n") {
		s := strings.TrimSpace(ln)
		if strings.HasPrefix(s, ".") && !strings.HasPrefix(s, ".view-org") {
			t.Errorf("org.css: unscoped selector %q — must be under .view-org", s)
		}
	}
	mustContain(t, "org.css", orgCSS, "--accent-strong")
}

// TestV2Chrome pins the global chrome (FRONTEND-V2-DESIGN.md §2 chrome): the shell
// mounts the app-wide ⌘K palette + toast host + notification center exactly once,
// the theme + density toggles persist and apply, ⌘K carries baseline nav/theme/
// signout commands, notification triggers include the LIVE approval-expiring poll,
// and the nav collapses behind a disclosure ≤700px. Copy routes through t().
func TestV2Chrome(t *testing.T) {
	// The shell owns the single overlay mount + the mobile disclosure toggle.
	shell := readRepoFile(t, "web2/src/shell.tsx")
	for _, s := range []string{"ChromeOverlays", "ChromeControls", "nav-toggle", "aria-expanded", "t("} {
		mustContain(t, "shell.tsx", shell, s)
	}
	// The single app-wide overlay instance (no per-hub ToastHost duplicates).
	overlays := readRepoFile(t, "web2/src/chrome/overlays.tsx")
	for _, s := range []string{"CommandPalette", "ToastHost", "NotificationCenter", "registerCommands"} {
		mustContain(t, "chrome/overlays.tsx", overlays, s)
	}
	// Hubs no longer mount their own ToastHost — the shell owns it.
	for _, f := range []string{"web2/src/views/trust.tsx", "web2/src/views/org.tsx"} {
		if strings.Contains(readRepoFile(t, f), "ToastHost") {
			t.Errorf("%s still mounts ToastHost — the shell owns the single instance", f)
		}
	}
	// Baseline ⌘K commands: navigate-to-hub + theme + density + sign out.
	cmds := readRepoFile(t, "web2/src/chrome/commands.ts")
	for _, s := range []string{"navigate", "cycleTheme", "cycleDensity", "/v1/auth/logout", "HUB_ORDER"} {
		mustContain(t, "chrome/commands.ts", cmds, s)
	}
	// Notification triggers: the LIVE approval-expiring poll + preview-marked others.
	notif := readRepoFile(t, "web2/src/chrome/notifications.ts")
	for _, s := range []string{"fetchApprovals", "expires_at", "pushNotification"} {
		mustContain(t, "chrome/notifications.ts", notif, s)
	}
	// Theme + density are persisted signals; compact density is a real token override.
	store := readRepoFile(t, "web2/src/store.tsx")
	for _, s := range []string{"density", "setDensity", "localStorage"} {
		mustContain(t, "store.tsx", store, s)
	}
	mustContain(t, "tokens.css", readRepoFile(t, "web2/src/styles/tokens.css"), `[data-density="compact"]`)
	mustContain(t, "main.tsx", readRepoFile(t, "web2/src/main.tsx"), "dataset.density")
}

// TestV2FleetHeatAndHonesty pins two fix-wave-A guarantees on the Fleet hub: the
// heatboard renders the viridis multiplier heat (not a flat grid), and the hub's
// LIVE tag is gated on a successful roster load — never claimed over a failed/
// empty/loading fetch (the honesty creed). An honesty-class fix earns a guard.
func TestV2FleetHeatAndHonesty(t *testing.T) {
	heat := readRepoFile(t, "web2/src/fleet/heatboard.tsx")
	mustContain(t, "heatboard.tsx", heat, "tileColors") // viridis multiplier fill (fleetmodel.ts)
	// A real <ul>/<li> of button tiles (regressing to <div role="list"> + <button
	// role="listitem"> would strip the button role from the a11y tree).
	mustContain(t, "heatboard.tsx", heat, `<ul class="heatboard"`)
	mustContain(t, "heatboard.tsx", heat, `<li key=`)

	fleet := readRepoFile(t, "web2/src/views/fleet.tsx")
	mustContain(t, "fleet.tsx", fleet, `function Head({ live }`)         // LIVE is a prop, not hardcoded
	mustContain(t, "fleet.tsx", fleet, `{live ? <span class="live-dot"`) // gated render
	mustContain(t, "fleet.tsx", fleet, `<Head live />`)                  // only the ok branch passes live
}

// TestV2LeversRolloutsB2 pins fix-wave-B2 on the Levers + Rollouts hubs:
//   - the three claim/preset pickers ARE the kit SegmentedControl (a hand-rolled
//     role=radiogroup button cluster with no arrow-key nav lies to AT — WCAG 4.1.2),
//   - the Rollouts honesty pill is PER PANEL: no hub-level pill stamping the LIVE
//     operate cluster as preview,
//   - the install-console phase ticks are DERIVED from live ring state (never a
//     hardcoded "first two are done"), and a load error reaches BOTH tables,
//   - the chrome spine follows the applied lever stack (the §3 signature moment),
//   - and the section-hue table + the number tween exist ONCE each.
func TestV2LeversRolloutsB2(t *testing.T) {
	sim := readRepoFile(t, "web2/src/levers/simulator.tsx")
	rollouts := readRepoFile(t, "web2/src/views/rollouts.tsx")
	stage := readRepoFile(t, "web2/src/rollouts/stage.tsx")
	live := readRepoFile(t, "web2/src/rollouts/live.tsx")
	logic := readRepoFile(t, "web2/src/rollouts/logic.ts")
	catalog := readRepoFile(t, "web2/src/levers/catalog.tsx")
	levers := readRepoFile(t, "web2/src/views/levers.tsx")
	spine := readRepoFile(t, "web2/src/bar/spine.tsx")
	store := readRepoFile(t, "web2/src/store.tsx")
	wired := readRepoFile(t, "web2/src/wired.tsx")

	// (1) kit SegmentedControl at all three sites; no hand-rolled radiogroup left.
	for _, f := range []struct{ name, src string }{
		{"levers/simulator.tsx", sim}, {"views/rollouts.tsx", rollouts}, {"rollouts/stage.tsx", stage},
	} {
		mustContain(t, f.name, f.src, "SegmentedControl")
		if strings.Contains(f.src, `role="radiogroup"`) {
			t.Errorf("%s still hand-rolls role=radiogroup — the kit SegmentedControl owns the roving-tabindex keyboard contract", f.name)
		}
	}

	// (2) the hero × carries its own honesty inline + an explain-this-number surface.
	mustContain(t, "simulator.tsx", sim, `<PreviewPill surface="levers" />`)
	mustContain(t, "simulator.tsx", sim, "ProvenancePopover")
	mustContain(t, "stage.tsx", stage, "ProvenancePopover")

	// (3) granular Rollouts pills — the hub-level pill is GONE (it stamped the LIVE
	// operate cluster as preview), each mock panel carries its own registry key.
	if strings.Contains(rollouts, `surface="rollouts"`) {
		t.Error("views/rollouts.tsx still stamps a hub-level preview pill over the LIVE operate cluster")
	}
	mustContain(t, "wired.tsx", wired, `'rollouts.stage': 'preview'`)
	mustContain(t, "wired.tsx", wired, `'rollouts.console': 'preview'`)
	mustContain(t, "stage.tsx", stage, `surface="rollouts.stage"`)
	mustContain(t, "live.tsx", live, `surface="rollouts.console"`)

	// (4) derived phase ticks + one error region covering BOTH tables.
	mustContain(t, "rollouts/logic.ts", logic, "export function phasesDone")
	mustContain(t, "live.tsx", live, "phasesDone(ro)")
	if strings.Contains(live, "data-done={i < 2") {
		t.Error("live.tsx still hardcodes data-done={i < 2} — phase ticks must derive from the live ring state")
	}
	if strings.Count(live, `t('rollouts.live.error')`) != 1 || strings.Count(live, "<Table") != 2 {
		t.Error("live.tsx must render ONE error region that replaces BOTH tables (a failed load is not an empty history)")
	}

	// (5) blast-radius readout announces; the no-plan state teaches (kit EmptyState).
	mustContain(t, "stage.tsx", stage, `role="status"`)
	mustContain(t, "stage.tsx", stage, "EmptyState")

	// (6) the catalog is searchable + grouped by plane.
	mustContain(t, "catalog.tsx", catalog, "type=\"search\"")
	mustContain(t, "catalog.tsx", catalog, "lev-group")
	mustContain(t, "catalog.tsx", catalog, "EmptyState")

	// (7) THE SPINE FOLLOWS THE STACK: Levers publishes its mix, the spine reads it,
	// and it is cleared on unmount so no other hub inherits a stale bar.
	mustContain(t, "store.tsx", store, "export const spineMix")
	mustContain(t, "levers.tsx", levers, "spineMix.value = { src: 'levers', mix }")
	mustContain(t, "levers.tsx", levers, "spineMix.value = null")
	mustContain(t, "spine.tsx", spine, "spineMix.value")

	// (8) ONE hue table + ONE tween: no view re-declares them.
	mustContain(t, "ui/hues.ts", readRepoFile(t, "web2/src/ui/hues.ts"), "export const SECTION_HUES")
	mustContain(t, "ui/tween.ts", readRepoFile(t, "web2/src/ui/tween.ts"), "export function useRoll")
	root := repoPath(t, "web2/src")
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		base := filepath.Base(path)
		if base == "hues.ts" || (!strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx")) {
			return nil
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		if strings.Contains(string(b), `'var(--sec-1)'`) {
			t.Errorf("%s re-declares the section-hue table — import it from ui/hues.ts (one table, one truth)", base)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// (9) no raw white on an accent fill: the contrast-token pair owns that seam.
	for _, css := range []string{"web2/src/views/levers.css", "web2/src/views/rollouts.css"} {
		if strings.Contains(readRepoFile(t, css), "#fff") {
			t.Errorf("%s hardcodes #fff — use var(--accent-contrast-ink) on var(--accent-strong)", filepath.Base(css))
		}
	}
}

// TestV2WaveC pins the five P1 defects the authed browser pass found, each with the
// red-proof that would catch its return:
//   - a 1-bucket series renders a DOT + an honest note (a 1-vertex polyline paints
//     NOTHING — the chart read as broken under a caption claiming data),
//   - the hub reveal animation does not FILL (a filling transform animation makes
//     every panel a permanent stacking context, which trapped the DatePicker popover
//     behind the next panel — mouse users could not pick a date at all),
//   - the visually-hidden data table cannot force the page wide (a <table> ignores
//     width:1px; it dragged the 360px viewport to 1215px),
//   - a never-set timestamp reads as "—", not "Jan 1, 1" (Go's zero time is a VALID
//     date, so the raw formatter happily rendered year 1),
//   - a stale lazy chunk (server rebuilt under an open tab) shows a reload prompt
//     instead of a blank hub.
func TestV2WaveC(t *testing.T) {
	chart := readRepoFile(t, "web2/src/ui/chart.tsx")
	appCSS := readRepoFile(t, "web2/src/styles/app.css")
	chartCSS := readRepoFile(t, "web2/src/ui/chart.css")
	i18n := readRepoFile(t, "web2/src/i18n.ts")
	router := readRepoFile(t, "web2/src/router.tsx")
	shell := readRepoFile(t, "web2/src/shell.tsx")
	api := readRepoFile(t, "web2/src/api.ts")
	stage := readRepoFile(t, "web2/src/rollouts/stage.tsx")

	// P1-1: the insufficient-data state exists in the kit AND in Pulse's sparkline.
	mustContain(t, "ui/chart.tsx", chart, "const sparse = xLabels.length < 2")
	mustContain(t, "ui/chart.tsx", chart, "kit-chart-note")
	mustContain(t, "i18n.ts", i18n, "'kit.chart.sparse'")
	mustContain(t, "pulse/sparkline.tsx", readRepoFile(t, "web2/src/pulse/sparkline.tsx"), "values.length === 1")

	// P1-2: the reveal must not FILL — `both` re-creates the stacking-context trap.
	mustContain(t, "app.css", appCSS, "animation: hub-settle 260ms var(--ease) backwards;")
	if strings.Contains(appCSS, "animation: hub-settle 260ms var(--ease) both;") {
		t.Error("app.css reveal is back to fill-mode `both` — every panel becomes a permanent stacking context and popovers (DatePicker) get painted over by the next panel")
	}
	// The defensive half: a panel holding an open popover outranks its later siblings.
	mustContain(t, "ui/controls.css", readRepoFile(t, "web2/src/ui/controls.css"), ".panel:has(.kit-date-pop)")

	// P1-3: the sr-only TABLE must not size to its content (it forced 1215px @360px).
	mustContain(t, "ui/chart.css", chartCSS, "table.kit-sr-only { table-layout: fixed; }")
	mustContain(t, "ui/table.css", readRepoFile(t, "web2/src/ui/table.css"), "table.kit-sr-only { table-layout: fixed; }")
	// The chrome spine itself has to be allowed to shrink (it was the 664px baseline).
	mustContain(t, "app.css", appCSS, ".app-frame, .spine-region, .nav-rail, .hub { min-inline-size: 0; }")

	// P1-4: the zero-time guard lives in the v2 formatter seam (v1's fmtDate is not ours).
	mustContain(t, "i18n.ts", i18n, "export function fmtDate")
	mustContain(t, "i18n.ts", i18n, "d.getUTCFullYear() <= 1")

	// P1-5: a rejected dynamic import becomes an honest reload prompt, not a blank hub.
	mustContain(t, "router.tsx", router, ".catch(")
	mustContain(t, "router.tsx", router, "setStale(true)")
	mustContain(t, "router.tsx", router, "app.stale.reload")
	mustContain(t, "i18n.ts", i18n, "'app.stale.title'")

	// P2-6: a 401 raises ONE re-auth banner in the chrome with a real sign-in action.
	mustContain(t, "api.ts", api, "export const sessionExpired")
	mustContain(t, "api.ts", api, "if (res.status === 401) sessionExpired.value = true;")
	mustContain(t, "shell.tsx", shell, "sessionExpired.value")
	mustContain(t, "shell.tsx", shell, "/v1/auth/login")
	// P3-13: the skip link.
	mustContain(t, "shell.tsx", shell, "skip-link")

	// P2-7: a rollout cannot be scheduled into the past.
	mustContain(t, "rollouts/stage.tsx", stage, "min={new Date().toISOString().slice(0, 10)}")

	// P2-10: the NDJSON export saves under a real filename, not "true".
	mustContain(t, "trust/audit.tsx", readRepoFile(t, "web2/src/trust/audit.tsx"), `download="audit-export.ndjson"`)
}

// TestV2BuildKeys pins board #20: the six UI-PENDING panels are BUILT against their
// real routes and tell the truth while the handlers land. The red-proofs matter more
// than the green here — each one is a lie the UI used to tell:
//   - a "Deploy to selected" button whose handler CLEARED THE SELECTION and posted
//     nothing (an operator had every reason to think a fleet mutation fired),
//   - "https://sso.example.com" rendered as the tenant's real issuer,
//   - "365 days" of audit retention — a policy FORK-6 ruled UNSERVABLE (purging the
//     hash chain invalidates every receipt anchor),
//   - "usage-sharing: opt-in" — a privacy claim nothing verified,
//   - two panels whose entire content was a sentence promising the feature.
//
// The preview pills STAY: the handlers are still 501, so nothing here is live yet.
// stripTSComments removes // line and /* */ block comments so a guard can assert on
// what the code SAYS TO A USER, not on what a comment says ABOUT it. (Without this,
// documenting the lie you just deleted would fail the test that checks it is gone.)
func stripTSComments(src string) string {
	var b strings.Builder
	for i := 0; i < len(src); i++ {
		if src[i] == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				for i < len(src) && src[i] != '\n' {
					i++
				}
				b.WriteByte('\n')
				continue
			}
			if src[i+1] == '*' {
				if end := strings.Index(src[i+2:], "*/"); end >= 0 {
					i += 2 + end + 1
					continue
				}
				break
			}
		}
		b.WriteByte(src[i])
	}
	return b.String()
}

func TestV2BuildKeys(t *testing.T) {
	i18n := stripTSComments(readRepoFile(t, "web2/src/i18n.ts"))
	api := readRepoFile(t, "web2/src/api.ts")
	bulk := readRepoFile(t, "web2/src/fleet/bulk.tsx")
	fleet := readRepoFile(t, "web2/src/views/fleet.tsx")
	compliance := readRepoFile(t, "web2/src/fleet/compliance.tsx")
	approvals := readRepoFile(t, "web2/src/trust/approvals.tsx")
	org := readRepoFile(t, "web2/src/org/settings.tsx")
	orgCode := stripTSComments(org)
	wired := readRepoFile(t, "web2/src/wired.tsx")

	// (1) THE FABRICATED LITERALS ARE GONE — from the catalog, not just from a view.
	for _, lie := range []string{
		"sso.example.com",            // invented issuer
		"'365 days'",                 // audit retention FORK-6 forbids
		"usage-sharing: opt-in",      // unverified privacy posture
		"'fleet.complianceBody'",     // "…lands when the policy-audit route wires"
		"'trust.appr.cancelPreview'", // "Requester-cancel lands in a later wave."
		"'org.sso.providerVal'", "'org.sso.issuerVal'", "'org.sso.clientIdVal'",
		"'org.ret.auditVal'", "'org.def.consentVal'",
	} {
		if strings.Contains(i18n, lie) {
			t.Errorf("i18n.ts still carries the fabricated literal %s — a panel bound to a real route must never render invented config", lie)
		}
	}

	// (2) The honest-state seam: a 501 is a FIRST-CLASS state, never a fake crash and
	// never an excuse to invent values.
	mustContain(t, "api.ts", api, "export async function apiGetPanel")
	mustContain(t, "api.ts", api, "export async function apiMutatePanel")
	mustContain(t, "api.ts", api, "res.status === 501")
	panelstate := readRepoFile(t, "web2/src/ui/panelstate.tsx")
	mustContain(t, "ui/panelstate.tsx", panelstate, "state.kind === 'pending'")
	mustContain(t, "i18n.ts", i18n, "'panel.pending.lead'")

	// (3) fleet.bulk — THE DANGEROUS ONE. No no-op handler may sit behind a Deploy or
	// Revoke label, and a full-roster selection must not ship as a mutation until the
	// four-eyes chokepoint lands (VAL-ROLL-010 / rollout.go:158).
	if strings.Contains(stripTSComments(fleet), "onClick={() => setSelected(new Set())}") {
		t.Error("fleet.tsx bulk buttons are no-ops again — a control labelled Deploy/Revoke that only clears the selection tells an operator a fleet mutation fired when nothing was sent")
	}
	mustContain(t, "fleet/bulk.tsx", bulk, "/v1/fleet/bulk/")
	mustContain(t, "fleet/bulk.tsx", bulk, "dev_ids")
	mustContain(t, "fleet/bulk.tsx", bulk, "const fleetWide =")
	mustContain(t, "fleet/bulk.tsx", bulk, "fleet.bulk.fleetWideBlocked")
	mustContain(t, "fleet/bulk.tsx", bulk, "if (res.kind === 'ready') onApplied();") // ONLY a real 2xx clears
	mustContain(t, "fleet/bulk.tsx", bulk, "fleet.bulk.pendingNoop")                 // 501 says: nothing changed

	// (4) fleet.compliance — a real panel on the real route, scoped to the drawer's
	// device (the route is fleet-wide; an unscoped table in a per-device drawer reads
	// as that device's findings while listing everyone's).
	mustContain(t, "fleet/compliance.tsx", compliance, "/v1/fleet/compliance")
	mustContain(t, "fleet/compliance.tsx", compliance, "devId")
	mustContain(t, "fleet.tsx", fleet, "<CompliancePanel devId={dev.dev_id} />")

	// (5) trust.approvals.cancel — requester-only, confirm-gated, and a 501 may never
	// imply the request was withdrawn (an approver cancelling someone else's request
	// would be a four-eyes bypass).
	mustContain(t, "trust/approvals.tsx", approvals, "cancelApproval")
	mustContain(t, "trust/approvals.tsx", approvals, "a.approved_by === mySub")
	mustContain(t, "trust/approvals.tsx", approvals, "trust.appr.cancelConfirm")
	mustContain(t, "i18n.ts", i18n, "'trust.appr.cancelPending'")
	mustContain(t, "trust/live.ts", readRepoFile(t, "web2/src/trust/live.ts"), "/cancel")

	// (6) org.sso / retention / defaults — bound to the real route, rendering ONLY
	// what the server says; the audit row states FORK-6's truth instead of a number.
	mustContain(t, "org/settings.tsx", org, "apiGetPanel<OrgSettingsDTO>('/v1/org/settings'")
	mustContain(t, "org/settings.tsx", org, "s.sso?.issuer")
	mustContain(t, "org/settings.tsx", org, "s.defaults?.usage_sharing")
	mustContain(t, "i18n.ts", i18n, "'org.ret.auditUnbounded'")
	if strings.Contains(orgCode, "audit_days") {
		t.Error("org/settings.tsx references audit_days — FORK-6: the audit chain is deliberately unbounded and the server does not serve that field")
	}

	// (7) THE FLIP RULE. This block used to assert "NOTHING FLIPPED — the handlers are
	// still 501", which was true when it was written and is now false: the mission-003
	// handlers landed. A snapshot assertion like that has to be deleted the moment the
	// world moves, and deleting an assertion is how a real invariant quietly goes with
	// it. So it is replaced by the rule the snapshot was standing in for:
	//
	//   a key is 'live' ⇒ its panel is BOUND to a real route.
	//
	// 'live' removes the preview pill, which is the SPA's honesty seam: it is a claim
	// that what you are looking at came from the server. A key flipped ahead of its
	// binding is a mock rendered without a pill — the exact lie ADR-E1 exists to
	// prevent. The org cluster is live because its panel reads GET /v1/org/settings
	// (asserted in (6) above) and branding writes PUT (asserted in TestV2Org);
	// both were live-verified against a real server on 2026-07-13.
	for _, k := range []string{
		"'org.sso': 'live'", "'org.branding': 'live'",
		"'org.retention': 'live'", "'org.defaults': 'live'",
	} {
		mustContain(t, "wired.tsx", wired, k)
	}
	// These stay preview until their UI does what it appears to do. fleet.bulk is the
	// sharpest: unpilled, an operator reading "Deploy to selected" believes a fleet
	// mutation fired. A pill is the only thing currently telling them otherwise.
	for _, k := range []string{"'fleet.bulk': 'preview'", "'kit': 'preview'"} {
		mustContain(t, "wired.tsx", wired, k)
	}
}
