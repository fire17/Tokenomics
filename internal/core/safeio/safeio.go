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
	// Symlink-escape guard (VAL-TEST-004): the lexical check above is necessary but
	// NOT sufficient — a symlink COMPONENT pre-planted inside the config dir (e.g.
	// `<cfg>/evil -> /etc`) would pass the lexical test yet redirect the eventual
	// write outside the config dir. Resolve the deepest already-existing ancestor of
	// the target (never walking above the config dir) and fail closed if its REAL
	// location lands outside the config dir's real location. If the config dir does
	// not exist yet, no such planted symlink can exist, so the lexical guard stands.
	if err := checkNoSymlinkEscape(dir, full); err != nil {
		return "", err
	}
	return full, nil
}

// checkNoSymlinkEscape fails closed when the deepest existing ancestor of full
// (at or below dir) resolves, through symlinks, to a location outside dir. It is
// the structural half of "the tool only writes under its own config dir": the
// lexical guard blocks `..`/absolute names, this blocks symlink redirection.
func checkNoSymlinkEscape(dir, full string) error {
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		// Config dir absent/unreadable → nothing planted under it can redirect us.
		return nil
	}
	// Find the deepest ancestor of full that already exists on disk. Because full
	// is lexically within dir and dir exists, this walk always terminates at dir
	// or a descendant of it — it never inspects a path above the config dir.
	anc := filepath.Dir(full)
	for {
		if _, statErr := os.Lstat(anc); statErr == nil {
			break
		}
		if anc == dir {
			return nil
		}
		anc = filepath.Dir(anc)
	}
	realAnc, err := filepath.EvalSymlinks(anc)
	if err != nil {
		return nil
	}
	rel, err := filepath.Rel(realDir, realAnc)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("safeio: config path resolves outside config dir via a symlink (%s -> %s)", anc, realAnc)
	}
	return nil
}

// CreatePrivate ensures the file at path exists with owner-only (0600) mode,
// creating it (and any parent dirs, 0700) if absent and tightening the mode on an
// existing file. Unlike the ConfigPath-confined writers above, this is a general
// 0600-create primitive for data files the tool owns OUTSIDE the config dir — the
// control-plane SQLite file (VAL-SEC-009), whose path an operator chooses. It
// centralizes the "at-rest data files are never world-readable" policy so callers
// do not each re-derive the mode bits. It does not truncate existing content.
func CreatePrivate(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("safeio: create dir for %s: %w", path, err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("safeio: create %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("safeio: close %s: %w", path, err)
	}
	// Tighten an already-existing file (a prior umask-relaxed create) to 0600.
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("safeio: chmod %s: %w", path, err)
	}
	return nil
}

// ChmodPrivate tightens an existing path to 0600 when it exists, ignoring a
// missing file (e.g. SQLite -wal/-shm sidecars that may not be present yet).
func ChmodPrivate(path string) error {
	if _, err := os.Stat(path); err != nil {
		return nil //nolint:nilerr // absent sidecar is fine
	}
	return os.Chmod(path, 0o600)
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

// AppendConfigFile appends line to name inside the config dir (creating the dir
// and any sub-dirs as needed), through the SAME ConfigPath escape guard as
// WriteConfigFileAtomic: an absolute name or one that escapes via ".." is
// refused, so an append can never write into a harness data directory
// (AGENTS.md hard rule #1, VAL-SAFEIO-001 / VAL-SAFETY-001). It returns the
// absolute path written.
//
// DEFERRED SEAM (RES-21): this guarded O_APPEND primitive is provided so the
// messaging segmentStore candidate can adopt append-log persistence later. The
// default ndjsonStore does not require it, and the segmentStore is deliberately
// NOT built this phase — the point of landing the primitive now is that its
// escape guard is pinned by TestSafeioAppendGuard, so a future consumer inherits
// the exact ConfigPath confinement rather than re-deriving it.
func AppendConfigFile(name string, line []byte, perm os.FileMode) (string, error) {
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
	f, err := os.OpenFile(full, os.O_APPEND|os.O_CREATE|os.O_WRONLY, perm)
	if err != nil {
		return "", fmt.Errorf("safeio: open append %s: %w", full, err)
	}
	if _, err := f.Write(line); err != nil {
		_ = f.Close()
		return "", fmt.Errorf("safeio: append %s: %w", full, err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("safeio: close append %s: %w", full, err)
	}
	return full, nil
}
