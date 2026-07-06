package cache

import (
	"encoding/json"
	"os"
)

// aggregateDoc is the serialized single-value fingerprinted cache: the shared
// schema version, the caller's opaque fingerprint of EVERY input that produced
// the value, and the opaque value blob. Unlike Store (a per-file map), this
// caches ONE already-assembled result and is valid only while the fingerprint
// still matches — so any input change flips it to a miss and the caller
// recomputes in full, never serving a partial-stale result.
type aggregateDoc struct {
	Version     int             `json:"version"`
	Fingerprint string          `json:"fingerprint"`
	Value       json.RawMessage `json:"value"`
}

// LoadAggregate returns the cached value at path IFF the file decodes, its
// schema version matches the current binary, and its stored fingerprint equals
// want. Every miss path (absent, unreadable, corrupt, version drift, or
// fingerprint drift) returns (nil,false) so the caller recomputes — a cache
// problem degrades to "slow", never to "wrong" or "crash".
//
// Soundness rides entirely on `want`: this layer only checks equality, so the
// caller MUST fold every input that affects the value into the fingerprint. The
// data package keys the aggregate on the JSONL set's (path,size,mtime) alone
// precisely because the cached records are a pure function of the file bytes and
// carry NO dependence on the wall clock (all time-window bucketing happens
// downstream), which is what makes a clock-independent fingerprint correct.
func LoadAggregate(path, want string) (json.RawMessage, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false // missing/unreadable → recompute
	}
	var doc aggregateDoc
	if json.Unmarshal(b, &doc) != nil || doc.Version != schemaVersion || doc.Fingerprint == "" {
		return nil, false // corrupt or written by an incompatible version → ignore
	}
	if doc.Fingerprint != want {
		return nil, false // the world changed → force a full recompute
	}
	return doc.Value, true
}

// SaveAggregate atomically writes value under fingerprint fp, gated by the shared
// schema version and bounded by the same byte cap as the per-file cache. An
// oversized value (a pathologically large record set) is SKIPPED rather than
// written — better to recompute next run than breach the hard cap — and reports
// no error, since the parse already succeeded and only the warm-cache benefit is
// lost. An empty fingerprint is refused: it would collide across unrelated worlds.
func SaveAggregate(path, fp string, value json.RawMessage) error {
	if fp == "" {
		return nil
	}
	if int64(len(value)) > defaultMaxBytes {
		return nil // over the cap → don't persist; recompute next run
	}
	b, err := json.Marshal(aggregateDoc{Version: schemaVersion, Fingerprint: fp, Value: value})
	if err != nil {
		return err
	}
	return writeAtomic(path, b)
}
