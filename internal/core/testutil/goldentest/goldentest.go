package goldentest

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// updateFlag is the canonical, repo-wide regeneration switch. Because it is
// registered exactly once here (not once per package), there is no risk of the
// duplicate-flag panic that hand-rolled per-package `-update` flags invite when
// two such packages ever link into one test binary.
var updateFlag = flag.Bool("goldenupdate", false,
	"rewrite golden files instead of comparing them")

// goldenSubdir is the fixed, per-package golden root (VAL-GOLDEN-001).
var goldenSubdir = filepath.Join("testdata", "golden")

// Updating reports whether this run REGENERATES goldens rather than comparing —
// true when -goldenupdate is set OR the UPDATE_GOLDEN env var is non-empty. Both
// switches drive the identical write path, so `go test ./... -goldenupdate` and
// `UPDATE_GOLDEN=1 make golden-update` are interchangeable. Tests that build an
// expensive fixture purely to compare may gate on this, but the Assert* helpers
// consult it internally, so most callers never need to.
func Updating() bool {
	return (updateFlag != nil && *updateFlag) || os.Getenv("UPDATE_GOLDEN") != ""
}

// Assert is the canonical golden primitive. It compares got byte-for-byte
// against testdata/golden/<name> (relative to the calling package). Under
// Updating() it (re)writes that file — creating parent dirs — and returns;
// otherwise it reads the committed bytes and fails the test on any mismatch,
// printing a focused diff and the exact regeneration command. name is a plain
// file name such as "snapshot_v1.golden"; forward slashes are allowed for
// sub-grouping and are normalized to the OS separator.
func Assert(tb testing.TB, got []byte, name string) {
	tb.Helper()
	AssertFile(tb, got, filepath.Join(goldenSubdir, filepath.FromSlash(name)))
}

// AssertFile is Assert against an EXPLICIT path (relative to the calling
// package, or any path the test can resolve). It is the entry point for goldens
// that do not live under the caller's testdata/golden — a golden produced by one
// package but stored in another's testdata dir (e.g. the snapshot golden written
// by engine but owned by snapshot), or an existing testdata/<name> golden being
// routed through the helper in place. Same compare/rewrite semantics as Assert.
func AssertFile(tb testing.TB, got []byte, path string) {
	tb.Helper()
	if Updating() {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			tb.Fatalf("goldentest: mkdir %s: %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			tb.Fatalf("goldentest: write %s: %v", path, err)
		}
		tb.Logf("goldentest: wrote %s (%d bytes)", path, len(got))
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		tb.Fatalf("goldentest: read golden %s: %v\n  regenerate with:  go test <pkg> -goldenupdate   (or: UPDATE_GOLDEN=1 make golden-update)", path, err)
	}
	if !bytes.Equal(got, want) {
		tb.Errorf("goldentest: %s golden mismatch — a serialized-contract change.\n"+
			"If intentional, bump the owning schema version and regenerate (`-goldenupdate`).\n%s",
			path, diff(want, got))
	}
}

// AssertJSON marshals v with the repo's canonical JSON encoder — SetEscapeHTML
// (false) so &,<,> survive verbatim (RES-9 / VAL-GOLDEN-004), 2-space indent, a
// single trailing newline — then defers to Assert. It is the right entry point
// for fixtures marshalled inside the test (wire types, allowlists, parity
// dumps); callers whose value already has a canonical Marshaler (e.g.
// Snapshot.JSON(), CentralReport.JSON()) pass those bytes to Assert directly.
func AssertJSON(tb testing.TB, v any, name string) {
	tb.Helper()
	got, err := MarshalCanonical(v)
	if err != nil {
		tb.Fatalf("goldentest: marshal %s: %v", name, err)
	}
	Assert(tb, got, name)
}

// MarshalCanonical is the shared canonical encoder used by AssertJSON and
// available to callers that need the same bytes outside a golden compare. It is
// deterministic for map-free, stable-key inputs and never HTML-escapes.
func MarshalCanonical(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	// json.Encoder.Encode appends exactly one '\n'; keep it as the canonical
	// single-trailing-newline form so goldens diff cleanly under `eol=lf`.
	return buf.Bytes(), nil
}

// diff renders a compact line-oriented view of the first divergence between want
// and got — enough to see WHAT moved without dumping two large blobs.
func diff(want, got []byte) string {
	wl := strings.Split(string(want), "\n")
	gl := strings.Split(string(got), "\n")
	n := len(wl)
	if len(gl) > n {
		n = len(gl)
	}
	for i := 0; i < n; i++ {
		var w, g string
		if i < len(wl) {
			w = wl[i]
		}
		if i < len(gl) {
			g = gl[i]
		}
		if w != g {
			var b strings.Builder
			b.WriteString("first difference at line ")
			b.WriteString(itoa(i + 1))
			b.WriteString(":\n")
			if i > 0 {
				b.WriteString("  ctx  " + prev(wl, i) + "\n")
			}
			b.WriteString("  want " + quote(w) + "\n")
			b.WriteString("  got  " + quote(g) + "\n")
			return b.String()
		}
	}
	return "(byte-length differs but no line differs: trailing-newline or CRLF drift — check .gitattributes `*.golden -text eol=lf`)"
}

func prev(lines []string, i int) string {
	if i-1 >= 0 && i-1 < len(lines) {
		return quote(lines[i-1])
	}
	return ""
}

func quote(s string) string {
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return "\"" + s + "\""
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	p := len(b)
	for i > 0 {
		p--
		b[p] = byte('0' + i%10)
		i /= 10
	}
	return string(b[p:])
}
