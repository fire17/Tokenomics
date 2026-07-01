// Package version carries the tool's release version and a content-addressed
// build id for the RUNNING binary. The build id lets the dev-mode reload banner
// prove which build is live (two rebuilds with different code get different ids,
// even when Version is unchanged), computed offline from the executable's own
// bytes — no VCS, no ldflags, no build tooling required.
package version

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"sync"
)

// Version is the human release version. Bump it (and RELEASE_NOTES.md) whenever
// meaningful changes land; the reload banner shows it alongside BuildID().
const Version = "0.1.12"

// buildID is memoized: hashing the executable is one-time-per-process work, so
// BuildID hides it behind a sync.Once and returns the same value on every call.
var (
	buildIDOnce sync.Once
	buildID     string
)

// BuildID returns the first 8 lowercase-hex chars of the sha256 of the running
// binary's bytes — a stable, content-addressed identity for THIS build. It is
// computed once (sync.Once) and cached. If the executable can't be located or
// read (unusual sandboxes), it falls back to a short hex stamp of the binary's
// mtime so the result is always 8 lowercase-hex chars and never empty.
func BuildID() string {
	buildIDOnce.Do(func() { buildID = computeBuildID() })
	return buildID
}

// computeBuildID hashes the executable's bytes; any failure degrades to the
// mtime fallback rather than erroring (the banner must never block on this).
func computeBuildID() string {
	exe, err := os.Executable()
	if err != nil {
		return mtimeStamp()
	}
	f, err := os.Open(exe)
	if err != nil {
		return mtimeStamp()
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return mtimeStamp()
	}
	return hex.EncodeToString(h.Sum(nil))[:8]
}

// mtimeStamp is the degraded build id: 8 lowercase-hex chars derived from the
// executable's modification time (which still changes on every rebuild). A stat
// failure yields all-zeros so the contract (8 hex chars) always holds.
func mtimeStamp() string {
	if exe, err := os.Executable(); err == nil {
		if fi, err := os.Stat(exe); err == nil {
			return fmt.Sprintf("%08x", uint32(fi.ModTime().Unix()))
		}
	}
	return "00000000"
}
