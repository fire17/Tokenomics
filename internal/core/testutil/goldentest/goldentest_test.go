package goldentest

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestAssert_UpdateThenCompareClean is the VAL-GOLDEN-001 evidence: a run under
// regeneration writes the target file, and a subsequent plain run compares
// clean. It drives Assert against a TEMP working dir so the real testdata tree
// is never touched.
func TestAssert_UpdateThenCompareClean(t *testing.T) {
	skipIfFlagUpdate(t)
	t.Chdir(t.TempDir()) // Go 1.24+: restored automatically at test end
	got := []byte("schema_version: 1\nvalue: 42\n")

	// Regeneration path: force Updating() via the env switch, write the golden.
	t.Setenv("UPDATE_GOLDEN", "1")
	Assert(t, got, "sample.golden")
	written, err := os.ReadFile(filepath.Join("testdata", "golden", "sample.golden"))
	if err != nil {
		t.Fatalf("golden not written under regeneration: %v", err)
	}
	if string(written) != string(got) {
		t.Fatalf("written golden = %q, want %q", written, got)
	}

	// Compare path: same bytes now compare clean (a passing Assert is a no-op).
	os.Unsetenv("UPDATE_GOLDEN")
	Assert(t, got, "sample.golden")
}

// TestAssert_MismatchFails proves a drifted byte turns the compare red — a
// mismatch must NOT silently pass.
func TestAssert_MismatchFails(t *testing.T) {
	skipIfFlagUpdate(t)
	t.Chdir(t.TempDir())
	t.Setenv("UPDATE_GOLDEN", "1")
	Assert(t, []byte("original\n"), "drift.golden")
	os.Unsetenv("UPDATE_GOLDEN")

	if !failsAssert(func(tb testing.TB) { Assert(tb, []byte("MUTATED\n"), "drift.golden") }) {
		t.Fatal("Assert did not fail on a byte-level golden mismatch")
	}
}

// TestMarshalCanonical_NoHTMLEscape proves the canonical encoder is
// HTML-unescaped (RES-9 / VAL-GOLDEN-004): &,<,> survive verbatim.
func TestMarshalCanonical_NoHTMLEscape(t *testing.T) {
	b, err := MarshalCanonical(map[string]string{"repo": "a<b>&c"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `"repo": "a<b>&c"`; !strings.Contains(string(b), want) {
		t.Fatalf("canonical JSON HTML-escaped the value; got %s", b)
	}
}

// skipIfFlagUpdate skips the compare-path self-tests when the whole suite runs
// under the persistent -goldenupdate flag (regeneration mode) — where "a
// mismatch fails" is intentionally not the behavior. Real golden tests simply
// rewrite under this flag; only these helper self-tests need the guard.
func skipIfFlagUpdate(t *testing.T) {
	t.Helper()
	if updateFlag != nil && *updateFlag {
		t.Skip("goldentest self-tests exercise the compare path; skipped under global -goldenupdate")
	}
}

// --- tiny local test scaffolding (no third-party deps) ----------------------

// failsAssert runs fn against a throwaway TB recorder in its own goroutine
// (Fatalf calls runtime.Goexit, mirroring *testing.T) and reports whether fn
// caused a failure — the standard trick for testing a testing helper.
func failsAssert(fn func(testing.TB)) bool {
	rec := &recorderTB{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn(rec)
	}()
	<-done
	return rec.failed
}

// recorderTB embeds testing.TB (nil) to satisfy the sealed interface; Assert
// only ever calls Helper/Errorf/Fatalf/Logf, all overridden here.
type recorderTB struct {
	testing.TB
	failed bool
}

func (r *recorderTB) Helper()               {}
func (r *recorderTB) Logf(string, ...any)   {}
func (r *recorderTB) Errorf(string, ...any) { r.failed = true }
func (r *recorderTB) Fatalf(string, ...any) { r.failed = true; runtime.Goexit() }
