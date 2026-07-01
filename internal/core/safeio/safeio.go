// Package safeio centralizes the filesystem policy from AGENTS.md hard rule #1:
// harness data (~/.claude, ~/.codex, cship config) is READ-ONLY, and the
// tool's own writes go ONLY under its config dir (~/.config/tokenomics or
// $XDG_CONFIG_HOME/tokenomics). Routing all reads/writes through this package
// keeps that invariant auditable and prevents an accidental write into a
// harness directory.
//
// This is a core engine package (VAL-ARCH-001): standard library only, never a
// presentation/TUI package.
package safeio

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ReadFile reads a file read-only. Harness data is consumed exclusively
// through reads; this package never opens harness paths for writing.
func ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

// ConfigDir returns the tool's own writable config directory, honoring
// $XDG_CONFIG_HOME and defaulting to ~/.config/tokenomics. The directory is
// not created; use EnsureConfigDir for that.
func ConfigDir() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("safeio: cannot resolve home dir: %w", err)
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "tokenomics"), nil
}

// EnsureConfigDir creates (if needed) and returns the config dir.
func EnsureConfigDir() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("safeio: create config dir: %w", err)
	}
	return dir, nil
}

// ConfigPath resolves name to an absolute path inside the config dir, refusing
// any name that would escape it (absolute paths, "..", etc.). This is the
// guard that makes "the tool only writes under its own config dir" structural.
func ConfigPath(name string) (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	if name == "" {
		return "", fmt.Errorf("safeio: empty config file name")
	}
	if filepath.IsAbs(name) {
		return "", fmt.Errorf("safeio: config name must be relative, got %q", name)
	}
	full := filepath.Join(dir, name)
	// Confirm the cleaned result is still within dir.
	rel, err := filepath.Rel(dir, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("safeio: config name %q escapes config dir", name)
	}
	return full, nil
}

// WriteConfigFile writes data to name inside the config dir (creating the dir
// and any sub-dirs as needed). It refuses names that escape the config dir,
// guaranteeing the tool never writes into a harness data directory. It returns
// the absolute path written.
func WriteConfigFile(name string, data []byte, perm os.FileMode) (string, error) {
	full, err := ConfigPath(name)
	if err != nil {
		return "", err
	}
	if _, err := EnsureConfigDir(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", fmt.Errorf("safeio: create dir for %s: %w", name, err)
	}
	if err := os.WriteFile(full, data, perm); err != nil {
		return "", fmt.Errorf("safeio: write %s: %w", full, err)
	}
	return full, nil
}

// WriteConfigFileAtomic writes data to name inside the config dir like
// WriteConfigFile, but durably: it writes a temp file in the SAME directory and
// os.Renames it into place, so a crash mid-write can never leave a truncated or
// corrupt file (the durability invariant for the authored-recs store). Same
// escape guard applies. It returns the absolute path written.
func WriteConfigFileAtomic(name string, data []byte, perm os.FileMode) (string, error) {
	full, err := ConfigPath(name)
	if err != nil {
		return "", err
	}
	if _, err := EnsureConfigDir(); err != nil {
		return "", err
	}
	dir := filepath.Dir(full)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("safeio: create dir for %s: %w", name, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(full)+".tmp-*")
	if err != nil {
		return "", fmt.Errorf("safeio: temp for %s: %w", name, err)
	}
	tmpName := tmp.Name()
	// Best-effort cleanup if we bail before the rename succeeds.
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("safeio: write temp %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("safeio: close temp %s: %w", tmpName, err)
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return "", fmt.Errorf("safeio: chmod temp %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, full); err != nil {
		return "", fmt.Errorf("safeio: rename %s -> %s: %w", tmpName, full, err)
	}
	return full, nil
}
