package store

import (
	"context"
	"strings"
	"time"

	"tokenomics/internal/wire"
)

// GrantConsent implements Store: it grants scope for a device and starts a fresh
// collection window. It is idempotent and clears any prior revoked/purged markers
// so a re-grant after a revoke collects anew. Grant is dev-only — the /v1/consent
// handler refuses an admin grant-on-behalf before ever calling this (CONSENT-007).
func (m *Memory) GrantConsent(ctx context.Context, devID, scope string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	cs := m.consents[devID]
	for i := range cs {
		if cs[i].Scope == scope {
			cs[i].GrantedAt = now
			cs[i].RevokedAt = nil
			cs[i].PurgeCompletedAt = nil
			m.consents[devID] = cs
			return nil
		}
	}
	m.consents[devID] = append(cs, Consent{DevID: devID, Scope: scope, GrantedAt: now})
	return nil
}

// RevokeConsent implements Store: it forces scope OFF and runs the two-phase purge
// synchronously (CONSENT-004/005/006). Because ingest re-checks live consent on
// every report, setting RevokedAt stops ingest for the scope immediately — any
// in-flight report carrying the just-revoked scope is rejected (CONSENT-004). It
// then erases that scope's previously-collected data, GCs orphaned skill blobs for
// skills.content, records a purge_completed_at PROOF on the consent row, and writes
// a hash-chained audit entry (the auditable proof, CONSENT-005). It returns the
// purge-completed time. Revoking a never-granted scope is a no-op forced opt-out
// that still records the proof + audit.
func (m *Memory) RevokeConsent(ctx context.Context, devID, scope, actor string) (time.Time, error) {
	m.mu.Lock()
	now := m.now()
	cs := m.consents[devID]
	found := false
	for i := range cs {
		if cs[i].Scope == scope {
			t := now
			cs[i].RevokedAt = &t
			found = true
			break
		}
	}
	if !found {
		t := now
		cs = append(cs, Consent{DevID: devID, Scope: scope, GrantedAt: now, RevokedAt: &t})
	}
	m.consents[devID] = cs

	// ---- Phase 2: purge the scope's previously-collected data --------------
	m.purgeScopeLocked(devID, scope)

	// Record the purge PROOF on the consent row.
	proof := m.now()
	for i := range m.consents[devID] {
		if m.consents[devID][i].Scope == scope {
			p := proof
			m.consents[devID][i].PurgeCompletedAt = &p
		}
	}
	m.mu.Unlock()

	// Audit AFTER releasing m.mu — AppendAudit takes the lock itself.
	_, _ = m.AppendAudit(ctx, actor, "", "consent.revoke", devID+"/"+scope,
		map[string]string{"dev_id": devID, "scope": scope})
	return proof, nil
}

// purgeScopeLocked erases every trace of a scope's data for a device. Caller holds
// m.mu. Report fields whose allowlist scope matches are deleted; usage rows are
// dropped for the usage scope; the hostname is cleared for inventory; the skill
// roster is dropped for skills.list; and for skills.content each referenced blob's
// dev is removed from the CAS refcount ledger and a blob whose refcount reaches
// zero is garbage-collected (CONSENT-006, P10).
func (m *Memory) purgeScopeLocked(devID, scope string) {
	for k, r := range m.reports {
		if k.dev != devID {
			continue
		}
		changed := false
		for fk := range r.Fields {
			if fieldScopeOf(fk) == scope {
				delete(r.Fields, fk)
				changed = true
			}
		}
		if scope == ScopeUsage && len(r.Usage) > 0 {
			r.Usage = nil
			changed = true
		}
		if changed {
			m.reports[k] = r
		}
	}

	switch scope {
	case ScopeInventory:
		if d, ok := m.devs[devID]; ok && d.Hostname != "" {
			d.Hostname = ""
			m.devs[devID] = d
		}
	case ScopeSkillsList:
		delete(m.skillRefs, devID)
	case ScopeSkillsContent:
		for sha, set := range m.blobDevs {
			if !set[devID] {
				continue
			}
			delete(set, devID)
			if len(set) == 0 {
				delete(m.blobs, sha)
				delete(m.blobDevs, sha)
				delete(m.skillGC, sha)
			}
		}
	}
}

// fieldScopeOf resolves the consent scope of an allowlisted report field key. It
// matches the most specific ReportScopes prefix (so skills.content.blob resolves to
// skills.content, not skills). A key outside the allowlist resolves to "".
func fieldScopeOf(field string) string {
	best := ""
	for _, s := range wire.ReportScopes {
		if field == s || strings.HasPrefix(field, s+".") {
			if len(s) > len(best) {
				best = s
			}
		}
	}
	return best
}

// SetDevHostname implements Store: it persists a device's hostname. Ingest calls it
// ONLY when the device grants inventory consent; without inventory consent the
// hostname is never written and reads substitute dev_id (PRIV-002).
func (m *Memory) SetDevHostname(ctx context.Context, devID, hostname string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devs[devID]
	if !ok {
		return ErrNotFound
	}
	d.Hostname = hostname
	m.devs[devID] = d
	return nil
}

// RefSkillBlob implements Store: it records that devID references the CAS blob sha
// so the refcount reflects distinct referencing devices. The upload path calls it
// after PutSkillBlob so a later skills.content purge can decrement and GC correctly
// (CONSENT-006). It is idempotent per (dev, sha).
func (m *Memory) RefSkillBlob(ctx context.Context, devID, sha256hex string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refBlobLocked(devID, sha256hex)
	return nil
}

// refBlobLocked adds devID to a blob's refcount set. Caller holds m.mu. It
// lazily initializes the ledger so a concurrently-edited constructor cannot leave
// it nil.
func (m *Memory) refBlobLocked(devID, sha string) {
	if m.blobDevs == nil {
		m.blobDevs = map[string]map[string]bool{}
	}
	set := m.blobDevs[sha]
	if set == nil {
		set = map[string]bool{}
		m.blobDevs[sha] = set
	}
	set[devID] = true
}

// BlobRefcount reports the number of distinct devices currently referencing the CAS
// blob sha — the refcount that GC keys on. It is a white-box test/inspection helper
// (not part of the Store interface).
func (m *Memory) BlobRefcount(sha256hex string) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.blobDevs[sha256hex])
}

// BlobCiphertext returns the raw stored CAS bytes for sha (nil when absent) —
// the blob's at-rest representation, exposed so tests can assert it is AES-GCM
// ciphertext (VAL-SEC-007) without reaching into the map. It is a white-box
// test/inspection helper (not part of the Store interface).
func (m *Memory) BlobCiphertext(sha256hex string) []byte {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.blobs[sha256hex]
}

// ConsentRow returns a device's consent row for a scope and whether one exists — a
// convenience reader so callers/tests can inspect PurgeCompletedAt without scanning
// the full Consents slice.
func (m *Memory) ConsentRow(ctx context.Context, devID, scope string) (Consent, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, c := range m.consents[devID] {
		if c.Scope == scope {
			return c, true, nil
		}
	}
	return Consent{}, false, nil
}
