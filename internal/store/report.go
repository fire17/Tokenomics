package store

import (
	"context"
	"sort"
	"time"
)

// reportKey is the natural key of a stored central report: (dev_id, generated_at)
// (RES-11b). generated_at is rendered in a canonical, stable form so a byte-
// identical re-send maps to the exact same row.
type reportKey struct {
	dev string
	gen string
}

// repKey renders the natural key for (devID, generatedAt). The timestamp is
// normalized to UTC RFC-3339 with nanosecond precision so an identical
// generated_at always yields an identical key regardless of the sender's zone.
func repKey(devID string, gen time.Time) reportKey {
	return reportKey{dev: devID, gen: gen.UTC().Format(time.RFC3339Nano)}
}

// UpsertReport implements Store. It persists rep VERBATIM under the natural key
// (DevID, GeneratedAt): a re-send of the same key updates-or-noops the single row
// (created=false) instead of creating a duplicate (RES-11b). No compliance or
// multiplier is re-derived here — rep is stored exactly as supplied (RES-6).
func (m *Memory) UpsertReport(ctx context.Context, rep Report) (bool, error) {
	if rep.ReceivedAt.IsZero() {
		rep.ReceivedAt = m.now()
	}
	k := repKey(rep.DevID, rep.GeneratedAt)
	m.mu.Lock()
	defer m.mu.Unlock()
	_, existed := m.reports[k]
	m.reports[k] = rep
	return !existed, nil
}

// DevReports implements Store: every retained report row for devID, ordered by
// ascending GeneratedAt (ReceivedAt breaks ties). Exactly one row exists per
// distinct (dev_id, generated_at) — the idempotency invariant (VAL-IDEM-002).
func (m *Memory) DevReports(ctx context.Context, devID string) ([]Report, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []Report{}
	for k, r := range m.reports {
		if k.dev == devID {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].GeneratedAt.Equal(out[j].GeneratedAt) {
			return out[i].GeneratedAt.Before(out[j].GeneratedAt)
		}
		return out[i].ReceivedAt.Before(out[j].ReceivedAt)
	})
	return out, nil
}

// HasBlob implements Store: whether the content-addressed skill blob is present.
// It reads the CAS keyed by content sha256 — the same map AddSkill/PutSkillBlob
// populate — so the report response can list only the shas the server lacks.
func (m *Memory) HasBlob(ctx context.Context, sha256hex string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.blobs[sha256hex]
	return ok, nil
}

// PutSkillBlob implements Store: AES-GCM-encrypt (only when NEW) and refcount a
// skill blob into the CAS keyed by its content sha256. An already-present sha
// bumps the refcount and returns created=false WITHOUT re-encrypting — the CAS
// dedupe guarantee (never pay/transfer/re-encrypt twice, VAL-REPORT-006).
func (m *Memory) PutSkillBlob(ctx context.Context, sha256hex string, plaintext []byte) (bool, error) {
	// Fast path: already stored → refcount bump only, no encrypt.
	m.mu.Lock()
	if _, ok := m.blobs[sha256hex]; ok {
		m.skillGC[sha256hex]++
		m.mu.Unlock()
		return false, nil
	}
	m.mu.Unlock()

	// New blob: encrypt outside the lock (the only place a seal happens).
	ct, err := m.cipher.seal(plaintext)
	if err != nil {
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.blobs[sha256hex]; ok { // lost a race — treat as existing, drop our ct
		m.skillGC[sha256hex]++
		return false, nil
	}
	m.blobs[sha256hex] = ct
	m.skillGC[sha256hex]++
	return true, nil
}
