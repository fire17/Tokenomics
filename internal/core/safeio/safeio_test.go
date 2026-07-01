package safeio

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigDirHonorsXDG(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	dir, err := ConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(tmp, "tokenomics"); dir != want {
		t.Errorf("ConfigDir = %q, want %q", dir, want)
	}
}

func TestWriteConfigFileStaysInDir(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)

	path, err := WriteConfigFile("economics.json", []byte("{}"), 0o644)
	if err != nil {
		t.Fatalf("WriteConfigFile: %v", err)
	}
	if !strings.HasPrefix(path, filepath.Join(tmp, "tokenomics")) {
		t.Errorf("wrote outside config dir: %s", path)
	}
	if b, _ := os.ReadFile(path); string(b) != "{}" {
		t.Errorf("file content = %q, want {}", b)
	}
}

func TestWriteConfigFileRejectsEscape(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)

	for _, bad := range []string{
		"../escape.json",
		"../../.claude/settings.json",
		"/etc/passwd",
		"",
	} {
		if _, err := WriteConfigFile(bad, []byte("x"), 0o644); err == nil {
			t.Errorf("WriteConfigFile(%q) should have been rejected", bad)
		}
	}
}
