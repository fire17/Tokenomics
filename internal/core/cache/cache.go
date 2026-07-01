// Package cache is the Tokenomics core's persistent per-file parse cache. It
// maps a source file (keyed by absolute path + mtime + size) to that file's
// already-parsed value, so a warm launch reuses prior work instead of
// re-reading and re-parsing hundreds of megabytes of immutable rollout JSONL on
// every start.
//
// The cache is deliberately dumb and generic: it stores opaque JSON values
// (json.RawMessage) and knows nothing about the record shapes it holds. The
// data package owns the value types and the marshal/unmarshal, so the cache
// never has to change when a record shape does — a single schema Version gate
// invalidates the whole file when those shapes are bumped.
//
// Correctness rules baked in:
//   - A hit requires path AND mtime AND size to match; any drift re-parses just
//     that file (the caller overwrites its entry).
//   - A missing, unreadable, corrupt, or version-mismatched cache file yields an
//     EMPTY store, i.e. a full re-parse — never a startup failure or wrong data.
//   - Save prunes entries never visited this run, so a deleted source file's
//     stale entry does not linger.
//
// This is a core engine package (VAL-ARCH-001): standard library only, plus the
// core safeio package for the tool's own config-dir policy. It never imports a
// presentation/TUI package, and its writes go ONLY under the tool config dir
// (AGENTS.md hard rule #1) — never into a harness data directory.
package cache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"tokenomics/internal/core/safeio"
)

// schemaVersion gates the whole cache file. Bump it whenever the on-disk shape
// of ANY cached value changes (e.g. a field added to a data record), so stale
// files from an older binary are ignored wholesale rather than mis-decoded.
const schemaVersion = 2

// Entry is one cached source file: its stat identity (size + mtime) plus the
// opaque parsed value the caller stored for it.
type Entry struct {
	Size    int64           `json:"s"`
	ModTime int64           `json:"m"` // UnixNano
	Value   json.RawMessage `json:"v"`

	// touched is in-memory only: set on any Lookup/Put this run so Save can prune
	// entries whose source file was not visited (e.g. it was deleted).
	touched bool `json:"-"`
}

// Store is an in-memory view of one on-disk cache file, safe for concurrent
// Lookup/Put from a parse worker pool. It is loaded with Open and flushed with
// Save; between those calls it is a plain synchronized map.
type Store struct {
	path    string
	mu      sync.Mutex
	entries map[string]*Entry
	dirty   bool // a Put happened → the file must be rewritten on Save
}

// diskFile is the serialized form: a version tag plus the entry map.
type diskFile struct {
	Version int               `json:"version"`
	Entries map[string]*Entry `json:"entries"`
}

// DefaultDir returns the tool's cache directory (the config dir's cache/
// subfolder), honoring $XDG_CONFIG_HOME via safeio. It never resolves to a
// harness data directory.
func DefaultDir() (string, error) {
	cfg, err := safeio.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cfg, "cache"), nil
}

// Open loads the cache file at path into a Store. A missing, unreadable,
// corrupt, or version-mismatched file yields an empty (but usable) Store, so
// the caller simply re-parses everything — a cache problem degrades to "slow",
// never to "wrong" or "crash".
func Open(path string) *Store {
	s := &Store{path: path, entries: map[string]*Entry{}}
	b, err := os.ReadFile(path)
	if err != nil {
		return s // missing/unreadable → empty store, full re-parse
	}
	var df diskFile
	if json.Unmarshal(b, &df) != nil || df.Version != schemaVersion || df.Entries == nil {
		return s // corrupt or written by an incompatible version → ignore it
	}
	s.entries = df.Entries
	return s
}

// Lookup returns the cached value for path when the entry exists and its stat
// identity (size AND mtime) still matches. It marks the entry visited either
// way, so a matched-or-stale-but-present file is retained across Save (a stale
// hit is overwritten by the caller's Put); a truly absent entry is left untouched
// and thus pruned. A nil receiver reports a miss so callers can stay
// cache-optional without nil checks.
func (s *Store) Lookup(path string, size, modTime int64) (json.RawMessage, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[path]
	if !ok {
		return nil, false
	}
	e.touched = true
	if e.Size != size || e.ModTime != modTime {
		return nil, false // file changed → force a re-parse of just this file
	}
	return e.Value, true
}

// Put stores (or replaces) the parsed value for path under its current stat
// identity and marks the file dirty so Save flushes it. A nil receiver is a
// no-op so callers can stay cache-optional.
func (s *Store) Put(path string, size, modTime int64, value json.RawMessage) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries[path] = &Entry{Size: size, ModTime: modTime, Value: value, touched: true}
	s.dirty = true
}

// Save prunes entries not visited this run (their source files are gone or out
// of scope) and, if anything changed, atomically rewrites the cache file. A
// fully warm run (all hits, nothing added or pruned) writes nothing — the
// warm-launch fast path. A nil receiver is a no-op.
func (s *Store) Save() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	pruned := false
	for k, e := range s.entries {
		if !e.touched {
			delete(s.entries, k)
			pruned = true
		}
	}
	if !s.dirty && !pruned {
		s.mu.Unlock()
		return nil // nothing changed → skip the write entirely
	}
	df := diskFile{Version: schemaVersion, Entries: s.entries}
	s.mu.Unlock()

	b, err := json.Marshal(df)
	if err != nil {
		return err
	}
	return writeAtomic(s.path, b)
}

// Len reports the number of live entries (test/introspection helper).
func (s *Store) Len() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

// writeAtomic writes b to path via a temp file + rename so a crash or a
// concurrent reader never observes a half-written cache. The temp file lives in
// the destination dir (same filesystem) so the rename is atomic.
func writeAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-parse-cache-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}
