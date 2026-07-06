package safeio

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// VAL-SEC-009: CreatePrivate materializes a file with owner-only (0600) mode,
// creating any absent parent dirs (0700) along the way. This is the at-rest
// "never world-readable" primitive for tool-owned data files OUTSIDE the config
// dir (e.g. the control-plane SQLite file at an operator-chosen path).
func TestCreatePrivate_CreatesFileMode0600(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix file mode bits are not meaningful on windows")
	}
	tmp := t.TempDir()
	// A nested path whose parent dirs do not exist yet, to exercise MkdirAll.
	path := filepath.Join(tmp, "data", "nested", "db.sqlite")

	if err := CreatePrivate(path); err != nil {
		t.Fatalf("CreatePrivate: %v", err)
	}

	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat created file: %v", err)
	}
	if got := fi.Mode().Perm(); got != 0o600 {
		t.Errorf("created file mode = %o, want 0600", got)
	}
	// Parent dir is created 0700 (owner-only) — no group/other traversal.
	di, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("stat parent dir: %v", err)
	}
	if got := di.Mode().Perm(); got != 0o700 {
		t.Errorf("parent dir mode = %o, want 0700", got)
	}
}

// CreatePrivate tightens an ALREADY-EXISTING file that was created with a laxer
// mode (a prior umask-relaxed create) down to 0600, and does NOT truncate its
// existing content.
func TestCreatePrivate_TightensExistingAndPreservesContent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix file mode bits are not meaningful on windows")
	}
	tmp := t.TempDir()
	path := filepath.Join(tmp, "db.sqlite")

	// Pre-create world-readable with content.
	if err := os.WriteFile(path, []byte("PAYLOAD"), 0o644); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o644 {
		t.Fatalf("precondition: file should be 0644, got %o", fi.Mode().Perm())
	}

	if err := CreatePrivate(path); err != nil {
		t.Fatalf("CreatePrivate: %v", err)
	}

	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o600 {
		t.Errorf("mode after tighten = %o, want 0600", got)
	}
	if b, _ := os.ReadFile(path); string(b) != "PAYLOAD" {
		t.Errorf("CreatePrivate truncated existing content: got %q, want PAYLOAD", b)
	}
}

// CreatePrivate fails (non-nil error) when a parent path component is a regular
// file, so MkdirAll cannot create the directory — the error is surfaced, not
// swallowed.
func TestCreatePrivate_ErrorWhenParentIsFile(t *testing.T) {
	tmp := t.TempDir()
	// "blocker" is a file; asking to create "blocker/child" must fail.
	blocker := filepath.Join(tmp, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CreatePrivate(filepath.Join(blocker, "child")); err == nil {
		t.Error("CreatePrivate under a file-as-directory must error")
	}
}

// CreatePrivate fails (non-nil error) when the target path is an existing
// directory: MkdirAll on its parent succeeds, but the O_WRONLY open of the dir
// itself cannot proceed, and the error is surfaced rather than swallowed.
func TestCreatePrivate_ErrorWhenTargetIsDir(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "iam-a-dir")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := CreatePrivate(dir); err == nil {
		t.Error("CreatePrivate on an existing directory must error")
	}
}

// WriteConfigFileAtomic surfaces (rather than swallows) a failure to stage its
// temp file: when the config dir is not writable, CreateTemp fails and the error
// propagates. Skipped under root, which bypasses unix permission checks.
func TestWriteConfigFileAtomic_ErrorWhenDirUnwritable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix permission bits are not enforced the same way on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory write permissions")
	}
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	cfg := filepath.Join(tmp, "tokenomics")
	if err := os.MkdirAll(cfg, 0o500); err != nil { // read+exec, NOT writable
		t.Fatal(err)
	}
	// Restore writability so t.TempDir cleanup can remove the tree.
	t.Cleanup(func() { _ = os.Chmod(cfg, 0o700) })

	// Top-level name so Dir(full)==cfg: MkdirAll is a no-op success and CreateTemp
	// in the unwritable dir is the operation that fails.
	if _, err := WriteConfigFileAtomic("state.json", []byte("x"), 0o600); err == nil {
		t.Error("WriteConfigFileAtomic into an unwritable config dir must error")
	}
}

// VAL-SEC-009: ChmodPrivate tightens an existing path to 0600.
func TestChmodPrivate_TightensExisting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix file mode bits are not meaningful on windows")
	}
	tmp := t.TempDir()
	path := filepath.Join(tmp, "sidecar-wal")
	if err := os.WriteFile(path, []byte("wal"), 0o644); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o644 {
		t.Fatalf("precondition: want 0644, got %o", fi.Mode().Perm())
	}

	if err := ChmodPrivate(path); err != nil {
		t.Fatalf("ChmodPrivate: %v", err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode after ChmodPrivate = %o, want 0600", fi.Mode().Perm())
	}
}

// ChmodPrivate is a no-op (returns nil) when the path is absent — a missing
// SQLite -wal/-shm sidecar is fine, not an error (the //nolint:nilerr path).
func TestChmodPrivate_AbsentPathIsNoOp(t *testing.T) {
	tmp := t.TempDir()
	absent := filepath.Join(tmp, "does-not-exist")
	if err := ChmodPrivate(absent); err != nil {
		t.Errorf("ChmodPrivate(absent) = %v, want nil (absent sidecar is fine)", err)
	}
	// And it did not create the file as a side effect.
	if _, err := os.Stat(absent); !os.IsNotExist(err) {
		t.Errorf("ChmodPrivate created a file for an absent path: %v", err)
	}
}
