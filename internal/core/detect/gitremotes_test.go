package detect

import (
	"context"
	"errors"
	"reflect"
	"runtime"
	"testing"
	"time"
)

// VAL-CORE-005: GitRemotes parses `git remote -v` output obtained through the
// injected Sources.Run seam into the deduplicated remote-URL list.
func TestGitRemotes(t *testing.T) {
	srcs := stubSources()
	var gotName string
	var gotArgs []string
	srcs.Run = func(_ context.Context, name string, args ...string) (string, error) {
		gotName, gotArgs = name, args
		return "origin\tgit@github.com:fire17/Tokenomics.git (fetch)\n" +
			"origin\tgit@github.com:fire17/Tokenomics.git (push)\n" +
			"upstream\thttps://example.com/up.git (fetch)\n" +
			"upstream\thttps://example.com/up.git (push)\n", nil
	}

	got, err := GitRemotes(context.Background(), srcs)
	if err != nil {
		t.Fatalf("GitRemotes: %v", err)
	}
	if gotName != "git" || !reflect.DeepEqual(gotArgs, []string{"remote", "-v"}) {
		t.Fatalf("ran %q %v through the seam, want git [remote -v]", gotName, gotArgs)
	}
	want := []string{"git@github.com:fire17/Tokenomics.git", "https://example.com/up.git"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("remotes = %v, want %v (deduped, first-seen order)", got, want)
	}
}

// VAL-CORE-005: a cancelled ctx / >5 s hang makes GitRemotes return PROMPTLY with
// an error, applies the hard 5 s deadline to the Run ctx, and leaks no goroutine.
func TestGitRemotes_CancelReturnsPromptlyNoLeak(t *testing.T) {
	before := runtime.NumGoroutine()

	ctx, cancel := context.WithCancel(context.Background())
	srcs := stubSources()
	ran := make(chan struct{})
	srcs.Run = func(runCtx context.Context, _ string, _ ...string) (string, error) {
		// The 5 s cap must be present as a deadline on the ctx GitRemotes passes in,
		// even though the test won't wait for it to fire.
		if _, ok := runCtx.Deadline(); !ok {
			t.Error("GitRemotes must apply a 5s deadline to the Run context")
		}
		close(ran)
		<-runCtx.Done() // a hang that respects cancellation (like exec.CommandContext)
		return "", runCtx.Err()
	}

	done := make(chan error, 1)
	go func() { _, err := GitRemotes(ctx, srcs); done <- err }()

	<-ran    // Run has started (deadline was asserted)
	cancel() // simulate cancellation / cut a >5 s hang short
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled GitRemotes must return an error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("GitRemotes did not return promptly after cancellation")
	}

	assertNoGoroutineLeak(t, before)
}

// A missing Run seam and a Run failure both surface as errors, never a panic.
func TestGitRemotes_ErrorPaths(t *testing.T) {
	if _, err := GitRemotes(context.Background(), Sources{}); err == nil {
		t.Error("nil Run seam must be an error")
	}
	srcs := stubSources()
	srcs.Run = func(context.Context, string, ...string) (string, error) {
		return "", errors.New("git: not a repository")
	}
	if _, err := GitRemotes(context.Background(), srcs); err == nil {
		t.Error("a Run failure must be surfaced as an error")
	}
}

// Blank / malformed `git remote -v` output yields an empty list, not a panic.
func TestGitRemotes_EmptyOutput(t *testing.T) {
	srcs := stubSources()
	srcs.Run = func(context.Context, string, ...string) (string, error) { return "\n  \n", nil }
	got, err := GitRemotes(context.Background(), srcs)
	if err != nil {
		t.Fatalf("GitRemotes: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("blank output must yield no remotes, got %v", got)
	}
}

// assertNoGoroutineLeak polls until the goroutine count settles back to the
// baseline (allowing one slack for runtime bookkeeping) or fails.
func assertNoGoroutineLeak(t *testing.T, before int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine() <= before+1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("goroutine leak: baseline=%d, after=%d", before, runtime.NumGoroutine())
}
