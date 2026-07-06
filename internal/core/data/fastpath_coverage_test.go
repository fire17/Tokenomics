package data

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

// claudeRoots/codexRoots fall back to the machine defaults when no roots are set,
// and pass explicit roots through unchanged — the branch the fingerprint relies on
// to cover exactly the file set the parse will scan.
func TestNativeProvider_EffectiveRoots(t *testing.T) {
	def := &NativeProvider{}
	if got := def.claudeRoots(); !reflect.DeepEqual(got, DefaultClaudeRoots()) {
		t.Errorf("claudeRoots() with no roots = %v, want DefaultClaudeRoots %v", got, DefaultClaudeRoots())
	}
	if got := def.codexRoots(); !reflect.DeepEqual(got, DefaultCodexRoots()) {
		t.Errorf("codexRoots() with no roots = %v, want DefaultCodexRoots %v", got, DefaultCodexRoots())
	}

	set := &NativeProvider{ClaudeRoots: []string{"/c"}, CodexRoots: []string{"/x"}}
	if got := set.claudeRoots(); len(got) != 1 || got[0] != "/c" {
		t.Errorf("claudeRoots() with explicit roots = %v, want [/c]", got)
	}
	if got := set.codexRoots(); len(got) != 1 || got[0] != "/x" {
		t.Errorf("codexRoots() with explicit roots = %v, want [/x]", got)
	}
}

// resolveCacheDir: caching off → (_, false); caching on with an explicit dir →
// that dir; caching on with an empty dir → the default (config dir's cache/).
func TestNativeProvider_ResolveCacheDir(t *testing.T) {
	off := &NativeProvider{}
	if _, ok := off.resolveCacheDir(); ok {
		t.Error("resolveCacheDir with caching off must report ok=false")
	}

	explicit := &NativeProvider{useCache: true, cacheDir: "/tmp/explicit-cache"}
	if dir, ok := explicit.resolveCacheDir(); !ok || dir != "/tmp/explicit-cache" {
		t.Errorf("resolveCacheDir explicit = (%q,%v), want (/tmp/explicit-cache,true)", dir, ok)
	}

	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	def := &NativeProvider{useCache: true} // empty cacheDir → DefaultDir
	dir, ok := def.resolveCacheDir()
	if !ok {
		t.Fatal("resolveCacheDir default should resolve when XDG_CONFIG_HOME is set")
	}
	if !strings.Contains(dir, filepath.Join("tokenomics", "cache")) {
		t.Errorf("default cache dir = %q, want under tokenomics/cache", dir)
	}
}

// The serial path (workers<=1) honors a cancelled context: it stops before the
// first parse and leaves every result slot at its zero value.
func TestMapFilesParallel_SerialCancelSkipsAll(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel up front

	var calls int32
	out := mapFilesParallel(ctx, []string{"a", "b", "c"}, 1, func(string) int {
		atomic.AddInt32(&calls, 1)
		return 7
	})
	if calls != 0 {
		t.Errorf("serial cancel ran fn %d time(s), want 0", calls)
	}
	for i, v := range out {
		if v != 0 {
			t.Errorf("out[%d] = %d, want 0 (cancelled → zero slot)", i, v)
		}
	}
}

// The parallel path (workers>1) also stops promptly under a cancelled context:
// with many files and up-front cancellation, only a bounded few (at most one per
// worker) can slip through before the dispatcher stops feeding — never all of
// them — and any un-run slot stays zero.
func TestMapFilesParallel_ParallelCancelStopsFeeding(t *testing.T) {
	files := make([]string, 500)
	for i := range files {
		files[i] = "f"
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var calls int32
	mapFilesParallel(ctx, files, 4, func(string) int {
		atomic.AddInt32(&calls, 1)
		return 1
	})
	if got := atomic.LoadInt32(&calls); got >= int32(len(files)) {
		t.Errorf("parallel cancel ran fn %d/%d times — dispatcher did not stop feeding", got, len(files))
	}
}
