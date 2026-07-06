package safeio

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// escapeNames are the path-escape write targets VAL-TEST-004 requires every
// safeio primitive to reject fail-closed: "" (empty), absolute paths, and every
// flavor of ".." traversal. Symlink-escape is exercised separately below because
// it needs a planted symlink on disk.
func escapeNames() []string {
	return []string{
		"",
		"/etc/passwd",
		"/tmp/escape.json",
		"../escape.json",
		"../../.claude/settings.json",
		"a/../../escape.json",
		"./../../escape.json",
	}
}

// VAL-TEST-004: ConfigPath and every write primitive built on it reject each
// path-escape target with a non-nil error and write ZERO bytes outside the
// config dir.
func TestConfigPath_RejectsEveryEscape(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)

	for _, bad := range escapeNames() {
		if _, err := ConfigPath(bad); err == nil {
			t.Errorf("ConfigPath(%q) = nil error, want rejection", bad)
		}
	}
}

// VAL-TEST-004: the write primitives (WriteConfigFile / WriteConfigFileAtomic /
// AppendConfigFile) reject every escape and leave nothing written outside dir.
func TestWritePrimitives_RejectEveryEscape(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)

	// A canary file just outside the config dir; a leaked write would clobber it.
	canary := filepath.Join(tmp, "CANARY")
	if err := os.WriteFile(canary, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}

	writers := map[string]func(string) error{
		"WriteConfigFile":       func(n string) error { _, e := WriteConfigFile(n, []byte("x"), 0o600); return e },
		"WriteConfigFileAtomic": func(n string) error { _, e := WriteConfigFileAtomic(n, []byte("x"), 0o600); return e },
		"AppendConfigFile":      func(n string) error { _, e := AppendConfigFile(n, []byte("x\n"), 0o600); return e },
	}
	for name, write := range writers {
		for _, bad := range escapeNames() {
			if err := write(bad); err == nil {
				t.Errorf("%s(%q) = nil error, want rejection", name, bad)
			}
		}
	}
	if b, _ := os.ReadFile(canary); string(b) != "untouched" {
		t.Errorf("a rejected write leaked outside the config dir: canary = %q", b)
	}
}

// VAL-TEST-004: a symlink COMPONENT pre-planted inside the config dir that points
// outside it must NOT let a write escape — ConfigPath resolves symlinks and fails
// closed, so no byte lands in the symlink target.
func TestSymlinkEscape_Rejected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink planting is unreliable on windows CI")
	}
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	cfg := filepath.Join(tmp, "tokenomics")
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir() // a dir OUTSIDE the config tree
	if err := os.Symlink(outside, filepath.Join(cfg, "evil")); err != nil {
		t.Skipf("cannot create symlink on this platform: %v", err)
	}

	// Every surface must refuse to resolve/write through the escaping symlink.
	if _, err := ConfigPath("evil/leak.json"); err == nil {
		t.Error("ConfigPath through an escaping symlink must be rejected")
	}
	if _, err := WriteConfigFileAtomic("evil/leak.json", []byte("PWNED"), 0o600); err == nil {
		t.Error("WriteConfigFileAtomic through an escaping symlink must be rejected")
	}
	if _, err := WriteConfigFile("evil/leak.json", []byte("PWNED"), 0o600); err == nil {
		t.Error("WriteConfigFile through an escaping symlink must be rejected")
	}
	if _, err := AppendConfigFile("evil/leak.json", []byte("PWNED\n"), 0o600); err == nil {
		t.Error("AppendConfigFile through an escaping symlink must be rejected")
	}
	// Nothing landed in the symlink target.
	if _, err := os.Stat(filepath.Join(outside, "leak.json")); err == nil {
		t.Error("a write escaped through the symlink into the outside dir")
	}
}

// A symlink that stays WITHIN the config dir is fine (not an escape) — the guard
// blocks redirection OUT, not benign internal links.
func TestSymlinkInsideConfigDir_Allowed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink planting is unreliable on windows CI")
	}
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	cfg := filepath.Join(tmp, "tokenomics")
	realSub := filepath.Join(cfg, "real")
	if err := os.MkdirAll(realSub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realSub, filepath.Join(cfg, "alias")); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	if _, err := WriteConfigFileAtomic("alias/ok.json", []byte("fine"), 0o600); err != nil {
		t.Errorf("a symlink that stays inside the config dir must be allowed: %v", err)
	}
}

// ReadFile is the read-only harness-data surface: it reads what exists and errors
// on a missing path (never panics).
func TestReadFile(t *testing.T) {
	tmp := t.TempDir()
	p := filepath.Join(tmp, "f.txt")
	if err := os.WriteFile(p, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadFile(p); err != nil || string(b) != "hello" {
		t.Errorf("ReadFile = (%q,%v), want (hello,nil)", b, err)
	}
	if _, err := ReadFile(filepath.Join(tmp, "missing")); err == nil {
		t.Error("ReadFile(missing) must error")
	}
}

// ConfigDir falls back to ~/.config/tokenomics when XDG_CONFIG_HOME is unset.
func TestConfigDir_HomeFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", home)
	dir, err := ConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".config", "tokenomics"); dir != want {
		t.Errorf("ConfigDir = %q, want %q", dir, want)
	}
}

// EnsureConfigDir creates the config dir (idempotently) and returns it.
func TestEnsureConfigDir_CreatesIdempotent(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	dir, err := EnsureConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Fatalf("EnsureConfigDir did not create a directory: %v", err)
	}
	// Second call is a no-op success.
	if _, err := EnsureConfigDir(); err != nil {
		t.Errorf("EnsureConfigDir second call: %v", err)
	}
}

// The happy path of every write primitive resolves under the config dir and is
// readable back — proving the guard permits legitimate names.
func TestWritePrimitives_HappyPath(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	cfg := filepath.Join(tmp, "tokenomics")

	p, err := WriteConfigFile("sub/a.json", []byte("A"), 0o644)
	if err != nil || !strings.HasPrefix(p, cfg) {
		t.Fatalf("WriteConfigFile = (%q,%v)", p, err)
	}
	if b, _ := os.ReadFile(p); string(b) != "A" {
		t.Errorf("content = %q, want A", b)
	}
	p2, err := WriteConfigFileAtomic("sub/b.json", []byte("B"), 0o644)
	if err != nil || !strings.HasPrefix(p2, cfg) {
		t.Fatalf("WriteConfigFileAtomic = (%q,%v)", p2, err)
	}
	if b, _ := os.ReadFile(p2); string(b) != "B" {
		t.Errorf("content = %q, want B", b)
	}
}
