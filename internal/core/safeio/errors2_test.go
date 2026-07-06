package safeio

import (
	"os"
	"path/filepath"
	"testing"
)

// When the destination NAME already exists as a directory, the atomic rename and
// the append open both fail — the primitives surface the error, never panic.
func TestWritePrimitives_DestinationIsDirectory(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	cfg := filepath.Join(tmp, "tokenomics")
	if err := os.MkdirAll(filepath.Join(cfg, "dst"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := WriteConfigFileAtomic("dst", []byte("x"), 0o600); err == nil {
		t.Error("atomic write onto an existing directory must error (rename fails)")
	}
	if _, err := AppendConfigFile("dst", []byte("x\n"), 0o600); err == nil {
		t.Error("append onto an existing directory must error (open fails)")
	}
	if _, err := WriteConfigFile("dst", []byte("x"), 0o600); err == nil {
		t.Error("write onto an existing directory must error")
	}
}

// ConfigPath resolves a nested, not-yet-existing name under an EXISTING config
// dir — exercising the symlink-guard's ancestor walk up to the config dir root.
func TestConfigPath_NestedMissingDirUnderExistingRoot(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	cfg := filepath.Join(tmp, "tokenomics")
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := ConfigPath("newsub/deeper/x.json")
	if err != nil {
		t.Fatalf("ConfigPath(nested missing) = %v, want ok", err)
	}
	if want := filepath.Join(cfg, "newsub", "deeper", "x.json"); p != want {
		t.Errorf("ConfigPath = %q, want %q", p, want)
	}
}

// ConfigDir errors when neither XDG_CONFIG_HOME nor HOME can be resolved.
func TestConfigDir_NoHomeErrors(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	// On unix os.UserHomeDir errors on an empty $HOME; guard the assertion so the
	// test is meaningful only where that holds.
	if _, err := os.UserHomeDir(); err == nil {
		t.Skip("this platform resolves a home dir without $HOME; branch not exercisable here")
	}
	if _, err := ConfigDir(); err == nil {
		t.Error("ConfigDir must error when no home dir can be resolved")
	}
	// The same unresolved-home error must propagate through the builders/writers.
	if _, err := EnsureConfigDir(); err == nil {
		t.Error("EnsureConfigDir must propagate the unresolved-home error")
	}
	if _, err := ConfigPath("x.json"); err == nil {
		t.Error("ConfigPath must propagate the unresolved-home error")
	}
	if _, err := WriteConfigFileAtomic("x.json", []byte("x"), 0o600); err == nil {
		t.Error("WriteConfigFileAtomic must propagate the unresolved-home error")
	}
}

// A DANGLING symlink component (points at a non-existent target) is not an escape
// the guard can resolve — EvalSymlinks fails, and the guard conservatively allows
// it (the subsequent write into a broken link just fails later, safely).
func TestConfigPath_DanglingSymlinkComponent(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	cfg := filepath.Join(tmp, "tokenomics")
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(tmp, "does-not-exist"), filepath.Join(cfg, "dangle")); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	// The dangling link stays lexically within cfg, so the guard does not reject
	// it outright; ConfigPath resolves without error.
	if _, err := ConfigPath("dangle/x.json"); err != nil {
		t.Errorf("ConfigPath over a dangling in-dir symlink = %v, want nil", err)
	}
}
