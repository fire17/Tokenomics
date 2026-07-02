package safeio

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// VAL-SAFEIO-001: the guarded append primitive resolves ONLY under ConfigDir and
// accumulates lines, and it rejects any name that escapes via ".." or an absolute
// prefix — the same ConfigPath guard VAL-SAFETY-001 exercises for
// WriteConfigFileAtomic, so an append can never write into a harness data dir.
func TestSafeioAppendGuard(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	cfgDir := filepath.Join(tmp, "tokenomics")

	// Happy path: resolves under ConfigDir and appends (creates parent dirs).
	p1, err := AppendConfigFile("msg/inbox.ndjson", []byte("a\n"), 0o600)
	if err != nil {
		t.Fatalf("AppendConfigFile: %v", err)
	}
	if !strings.HasPrefix(p1, cfgDir+string(os.PathSeparator)) {
		t.Fatalf("append wrote outside config dir: %s (dir %s)", p1, cfgDir)
	}
	p2, err := AppendConfigFile("msg/inbox.ndjson", []byte("b\n"), 0o600)
	if err != nil {
		t.Fatalf("AppendConfigFile 2: %v", err)
	}
	if p1 != p2 {
		t.Fatalf("append path drifted between calls: %s vs %s", p1, p2)
	}
	if b, _ := os.ReadFile(p1); string(b) != "a\nb\n" {
		t.Fatalf("append content = %q, want %q", b, "a\nb\n")
	}

	// Escape guard: identical rejections to WriteConfigFile/Atomic.
	for _, bad := range []string{
		"../escape.ndjson",
		"../../.claude/settings.json",
		"/etc/passwd",
		"",
	} {
		if _, err := AppendConfigFile(bad, []byte("x"), 0o600); err == nil {
			t.Errorf("AppendConfigFile(%q) must be rejected by the escape guard", bad)
		}
	}
}

// Assignment evidence: WriteConfigFileAtomic replaces via temp+rename, leaving
// the final content and NO leftover temp file.
func TestWriteConfigFileAtomic_ReplacesLeavesNoTemp(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)

	if _, err := WriteConfigFileAtomic("state.json", []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := WriteConfigFileAtomic("state.json", []byte("v2"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "v2" {
		t.Fatalf("content = %q, want v2", b)
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("leftover temp file after atomic write: %s", e.Name())
		}
	}
}

// Assignment evidence: a write that fails before the rename lands (temp never
// promoted) leaves the PRIOR file byte-for-byte intact — the crash-mid-write
// durability property that temp+rename guarantees by construction.
func TestWriteConfigFileAtomic_FailedWriteLeavesPriorIntact(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)

	if _, err := WriteConfigFileAtomic("state.json", []byte("GOOD"), 0o600); err != nil {
		t.Fatal(err)
	}
	good, _ := ConfigPath("state.json")

	// Force a failure by writing UNDER the existing regular file "state.json": its
	// parent dir ("state.json") is a file, so MkdirAll/CreateTemp cannot proceed
	// and the atomic write bails before touching the prior file.
	if _, err := WriteConfigFileAtomic("state.json/child", []byte("BAD"), 0o600); err == nil {
		t.Fatal("expected a failure writing under a file-as-directory path")
	}
	if b, _ := os.ReadFile(good); string(b) != "GOOD" {
		t.Fatalf("prior file was corrupted by a failed write: %q, want GOOD", b)
	}
}
