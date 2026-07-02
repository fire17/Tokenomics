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

// Bounded-cache caps (RES-14, P16). Without these a machine with hundreds of
// thousands of session files, or a few pathologically large ones, could grow the
// on-disk cache file without limit. Put enforces BOTH caps within a run by
// evicting the least-recently-touched entries; Save re-enforces them before it
// serializes, so the persisted file is never larger than maxBytes.
const (
	// defaultMaxEntries bounds the number of cached source files retained in a run.
	defaultMaxEntries = 50_000
	// defaultMaxBytes bounds the serialized cache file's size (64 MiB).
	defaultMaxBytes int64 = 64 << 20

	// perEntryOverhead is an UPPER bound on the JSON structure bytes one entry
	// adds to the serialized file beyond its key+value bytes:
	// `"<key>":{"s":<int64>,"m":<int64>,"v":<value>}` plus a separator comma —
	// field names/braces/quotes (~19) + two int64s (<=20 digits each) + comma.
	// Over-counting keeps the accounted total an upper bound on the real file
	// size, so "accounted <= maxBytes" guarantees "file <= maxBytes".
	perEntryOverhead = 64
	// docOverhead upper-bounds the fixed envelope `{"version":N,"entries":{}}`.
	docOverhead = 64
)

// Entry is one cached source file: its stat identity (size + mtime) plus the
// opaque parsed value the caller stored for it.
type Entry struct {
	Size    int64           `json:"s"`
	ModTime int64           `json:"m"` // UnixNano
	Value   json.RawMessage `json:"v"`

	// touched is in-memory only: set on any Lookup/Put this run so Save can prune
	// entries whose source file was not visited (e.g. it was deleted).
	touched bool `json:"-"`
	// seq is an in-memory recency stamp bumped on every Lookup/Put; the entry with
	// the smallest seq is the least-recently-touched and is evicted first when a
	// cap is exceeded. Zero means "not touched this run".
	seq uint64 `json:"-"`
	// bytes is the entry's accounted (upper-bound) contribution to the serialized
	// file, cached so eviction can adjust curBytes without recomputing.
	bytes int64 `json:"-"`
}

// Store is an in-memory view of one on-disk cache file, safe for concurrent
// Lookup/Put from a parse worker pool. It is loaded with Open and flushed with
// Save; between those calls it is a plain synchronized map bounded by two caps.
type Store struct {
	path    string
	mu      sync.Mutex
	entries map[string]*Entry
	dirty   bool // a Put happened → the file must be rewritten on Save

	// Caps and running accounting (all guarded by mu). maxEntries/maxBytes are
	// fields (not consts) so tests can shrink them to exercise eviction without
	// inserting tens of thousands of entries; Open seeds the production defaults.
	maxEntries int
	maxBytes   int64
	curBytes   int64  // accounted (upper-bound) serialized size of live entries
	seqCounter uint64 // monotonic recency source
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
	s := &Store{
		path:       path,
		entries:    map[string]*Entry{},
		maxEntries: defaultMaxEntries,
		maxBytes:   defaultMaxBytes,
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return s // missing/unreadable → empty store, full re-parse
	}
	var df diskFile
	if json.Unmarshal(b, &df) != nil || df.Version != schemaVersion || df.Entries == nil {
		return s // corrupt or written by an incompatible version → ignore it
	}
	s.entries = df.Entries
	// Seed the byte accounting from the loaded entries so the very first Put
	// evicts correctly against a warm store.
	for k, e := range s.entries {
		e.bytes = entryBytes(k, e.Value)
		s.curBytes += e.bytes
	}
	return s
}

// entryBytes returns the accounted (upper-bound) serialized size of one entry.
func entryBytes(key string, value json.RawMessage) int64 {
	return int64(len(key)) + int64(len(value)) + perEntryOverhead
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
	s.seqCounter++
	e.seq = s.seqCounter // touching an entry makes it most-recently-used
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
	// Replace-in-place accounting: drop the old entry's byte contribution first.
	if old, ok := s.entries[path]; ok {
		s.curBytes -= old.bytes
	}
	s.seqCounter++
	e := &Entry{Size: size, ModTime: modTime, Value: value, touched: true, seq: s.seqCounter}
	e.bytes = entryBytes(path, value)
	s.entries[path] = e
	s.curBytes += e.bytes
	s.dirty = true
	s.evictToCaps()
}

// evictToCaps evicts the least-recently-touched entries until BOTH the entry
// count and the accounted byte total fit within the caps. Callers hold s.mu.
// A single entry that alone exceeds the byte budget is dropped too (better to
// re-parse that file next run than to breach the hard cap) — so the invariant
// holds unconditionally, even for the just-inserted entry. Eviction bumps the
// dirty flag so Save persists the smaller set.
func (s *Store) evictToCaps() {
	for len(s.entries) > 0 &&
		(len(s.entries) > s.maxEntries || docOverhead+s.curBytes > s.maxBytes) {
		var (
			victimKey string
			victim    *Entry
		)
		for k, e := range s.entries {
			if victim == nil || e.seq < victim.seq {
				victimKey, victim = k, e
			}
		}
		delete(s.entries, victimKey)
		s.curBytes -= victim.bytes
		s.dirty = true
	}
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
			s.curBytes -= e.bytes
			pruned = true
		}
	}
	// Re-enforce the caps before serializing so the persisted file can never be
	// larger than maxBytes even if a warm store was loaded already over-cap.
	before := len(s.entries)
	s.evictToCaps()
	if len(s.entries) != before {
		pruned = true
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
