package safeio

import (
	"os"
	"path/filepath"
	"testing"
)

// EnsureConfigDir fails closed when the config dir cannot be created — here the
// XDG base is a regular FILE, so MkdirAll(<file>/tokenomics) errors.
func TestEnsureConfigDir_MkdirFails(t *testing.T) {
	tmp := t.TempDir()
	fileBase := filepath.Join(tmp, "not-a-dir")
	if err := os.WriteFile(fileBase, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", fileBase)
	if _, err := EnsureConfigDir(); err == nil {
		t.Error("EnsureConfigDir must error when the config dir cannot be created")
	}
}

// Every write primitive surfaces the EnsureConfigDir failure (XDG base is a file)
// rather than panicking or writing anywhere.
func TestWritePrimitives_EnsureDirFailurePropagates(t *testing.T) {
	tmp := t.TempDir()
	fileBase := filepath.Join(tmp, "not-a-dir")
	if err := os.WriteFile(fileBase, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", fileBase)

	if _, err := WriteConfigFile("a.json", []byte("x"), 0o600); err == nil {
		t.Error("WriteConfigFile must error when the config dir cannot be created")
	}
	if _, err := WriteConfigFileAtomic("a.json", []byte("x"), 0o600); err == nil {
		t.Error("WriteConfigFileAtomic must error when the config dir cannot be created")
	}
	if _, err := AppendConfigFile("a.json", []byte("x\n"), 0o600); err == nil {
		t.Error("AppendConfigFile must error when the config dir cannot be created")
	}
}

// When a NAME's parent component is an existing regular file, the per-name
// MkdirAll (and, for append/write, the open) fails — every primitive errors and
// writes nothing. Exercises the name-directory creation failure branch.
func TestWritePrimitives_ParentIsFile(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	cfg := filepath.Join(tmp, "tokenomics")
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	// A regular file where a directory would need to be.
	if err := os.WriteFile(filepath.Join(cfg, "reg"), []byte("f"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := WriteConfigFile("reg/child.json", []byte("x"), 0o600); err == nil {
		t.Error("WriteConfigFile under a file-as-dir must error")
	}
	if _, err := WriteConfigFileAtomic("reg/child.json", []byte("x"), 0o600); err == nil {
		t.Error("WriteConfigFileAtomic under a file-as-dir must error")
	}
	if _, err := AppendConfigFile("reg/child.json", []byte("x\n"), 0o600); err == nil {
		t.Error("AppendConfigFile under a file-as-dir must error")
	}
}
