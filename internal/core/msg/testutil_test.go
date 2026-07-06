package msg

import (
	"os"
	"path/filepath"
	"testing"
)

// setupStoreEnv points $XDG_CONFIG_HOME at a fresh temp dir — the safeio
// escape guard then confines the store there (the same isolation idiom the
// usercatalog golden tests use) — and returns the absolute log path inside
// it for tests that pre-seed or inspect the file directly. The companion
// index lives at indexPathFor(t).
func setupStoreEnv(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", base)
	dir := filepath.Join(base, "tokenomics")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, StoreName)
}

// indexPathFor returns the index path inside the current test config dir.
func indexPathFor(t *testing.T) string {
	t.Helper()
	return filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "tokenomics", IndexName)
}
