package cache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A missing cache file yields a usable empty store (full re-parse), never an error.
func TestOpen_MissingFileYieldsEmpty(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "does-not-exist.json"))
	if s.Len() != 0 {
		t.Fatalf("Len = %d, want 0 for a missing cache", s.Len())
	}
	if _, hit := s.Lookup("/x", 1, 2); hit {
		t.Fatal("Lookup on an empty store must miss")
	}
}

// Put then Lookup: an exact size+mtime match hits; any drift on either misses so
// the caller re-parses just that file.
func TestPutLookup_HitAndStatDriftMiss(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "c.json"))
	s.Put("/f", 10, 100, json.RawMessage(`{"a":1}`))

	if raw, hit := s.Lookup("/f", 10, 100); !hit || string(raw) != `{"a":1}` {
		t.Fatalf("exact match: hit=%v raw=%s, want hit with {\"a\":1}", hit, raw)
	}
	if _, hit := s.Lookup("/f", 11, 100); hit {
		t.Fatal("size drift must miss")
	}
	if _, hit := s.Lookup("/f", 10, 101); hit {
		t.Fatal("mtime drift must miss")
	}
	if _, hit := s.Lookup("/other", 10, 100); hit {
		t.Fatal("absent path must miss")
	}
}

// Save then re-Open round-trips entries through the on-disk file.
func TestSaveReload_RoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	s := Open(p)
	s.Put("/f", 10, 100, json.RawMessage(`"v"`))
	if err := s.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	s2 := Open(p)
	if raw, hit := s2.Lookup("/f", 10, 100); !hit || string(raw) != `"v"` {
		t.Fatalf("reload: hit=%v raw=%s, want hit with \"v\"", hit, raw)
	}
}

// A corrupt (non-JSON) cache file is ignored → empty store → full re-parse.
func TestOpen_CorruptFileYieldsEmpty(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(p, []byte("}{ this is not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Open(p)
	if s.Len() != 0 {
		t.Fatalf("Len = %d, want 0 for a corrupt cache", s.Len())
	}
	if _, hit := s.Lookup("/f", 1, 2); hit {
		t.Fatal("corrupt cache must miss (full re-parse)")
	}
}

// A cache written by an incompatible schema version is ignored wholesale.
func TestOpen_VersionMismatchYieldsEmpty(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	b, _ := json.Marshal(diskFile{
		Version: schemaVersion + 999,
		Entries: map[string]*Entry{"/f": {Size: 1, ModTime: 2, Value: json.RawMessage(`"x"`)}},
	})
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	s := Open(p)
	if s.Len() != 0 {
		t.Fatalf("Len = %d, want 0 on version mismatch", s.Len())
	}
}

// Save prunes entries never visited this run (their source files are gone / out
// of scope), while visited entries survive.
func TestSave_PrunesUnvisitedEntries(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	s := Open(p)
	s.Put("/a", 1, 1, json.RawMessage(`1`))
	s.Put("/b", 1, 1, json.RawMessage(`2`))
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}

	// Reopen and visit only /a, then save — /b was never visited → pruned.
	s2 := Open(p)
	if _, hit := s2.Lookup("/a", 1, 1); !hit {
		t.Fatal("/a should hit on the warm store")
	}
	if err := s2.Save(); err != nil {
		t.Fatal(err)
	}

	s3 := Open(p)
	if _, hit := s3.Lookup("/a", 1, 1); !hit {
		t.Fatal("/a must survive (it was visited)")
	}
	if _, hit := s3.Lookup("/b", 1, 1); hit {
		t.Fatal("/b must be pruned (never visited this run)")
	}
}

// A stale-but-present entry (looked up with drifted stat) is retained, not
// pruned — the caller re-parses and overwrites it via Put.
func TestSave_KeepsStaleButVisitedEntry(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	s := Open(p)
	s.Put("/a", 1, 1, json.RawMessage(`1`))
	s.Save()

	s2 := Open(p)
	if _, hit := s2.Lookup("/a", 2, 2); hit { // drifted stat → miss, but marks visited
		t.Fatal("drifted stat must miss")
	}
	s2.Put("/a", 2, 2, json.RawMessage(`9`)) // caller re-parses and refreshes
	s2.Save()

	s3 := Open(p)
	if raw, hit := s3.Lookup("/a", 2, 2); !hit || string(raw) != `9` {
		t.Fatalf("refreshed entry: hit=%v raw=%s, want hit with 9", hit, raw)
	}
}

// A nil *Store is fully usable as a "no cache" — the parsers rely on this to stay
// cache-optional without nil checks.
func TestNilStore_Safe(t *testing.T) {
	var s *Store
	if _, hit := s.Lookup("/f", 1, 2); hit {
		t.Fatal("nil Lookup must miss")
	}
	s.Put("/f", 1, 2, json.RawMessage(`1`)) // must not panic
	if err := s.Save(); err != nil {
		t.Fatalf("nil Save: %v", err)
	}
	if s.Len() != 0 {
		t.Fatalf("nil Len = %d, want 0", s.Len())
	}
}
