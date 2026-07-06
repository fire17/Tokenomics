package store

import (
	"context"

	"tokenomics/internal/audit"
)

// The hash-chained, tamper-evident audit log (internal/audit) is a DISTINCT
// concern from the consent-compliance AuditEntry/AuditLog surface declared in
// store.go (that one records consent revoke/purge events, CONSENT-005). This file
// owns the privileged-action tamper-evidence chain (VAL-AUDIT-001..006); it uses
// audit.Entry directly to avoid a name clash with that store.AuditEntry type.

// AppendAudit appends one hash-chained audit record for a privileged action and
// returns the sealed entry (DESIGN §17, P17). It assigns the next 1-based Seq,
// stamps the server clock, and chains entry_hash = H(prev_hash ‖ entry) off the
// previous entry (or the genesis anchor for the first). The append is a single
// in-memory hash + slice-append — well under the <5ms off-hot-path budget
// (DESIGN §11). detail carries structured, non-secret context only.
func (m *Memory) AppendAudit(ctx context.Context, actor, role, action, target string, detail map[string]string) (audit.Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.auditSeq++
	prev := audit.GenesisHash
	if n := len(m.audit); n > 0 {
		prev = m.audit[n-1].EntryHash
	}
	e := audit.Seal(prev, audit.Entry{
		Seq:    m.auditSeq,
		At:     m.now().UTC(),
		Actor:  actor,
		Role:   role,
		Action: action,
		Target: target,
		Detail: detail,
	})
	m.audit = append(m.audit, e)
	return e, nil
}

// AuditEntries returns a copy of the full audit chain in append order. It is the
// read surface the auditor-facing GET /v1/audit route and the chain-verification
// pass consume. The chain is intentionally UNBOUNDED (the one documented P10
// exception — a tamper-evident compliance record); cold-storage export +
// checkpointed truncation is SEAM-AUDIT-ARCHIVE and is NOT applied here.
func (m *Memory) AuditEntries(ctx context.Context) ([]audit.Entry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]audit.Entry, len(m.audit))
	copy(out, m.audit)
	return out, nil
}

// VerifyAuditChain recomputes the hash chain and reports whether it is intact.
// ok=true (brokenAt=-1) means every entry_hash chains correctly; a break returns
// the index of the first entry whose stored hash no longer matches — the tamper
// point (VAL-AUDIT-001).
func (m *Memory) VerifyAuditChain(ctx context.Context) (brokenAt int, ok bool, err error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	at, good := audit.VerifyChain(m.audit)
	return at, good, nil
}

// MutateAuditForTest rewrites a stored audit row's Detail WITHOUT resealing its
// hash — simulating a direct DB edit of detail_json for the tamper-evidence tests
// (VAL-AUDIT-001). It is a TEST-SUPPORT hook (like the fixture helpers); production
// code never mutates a sealed audit row.
func (m *Memory) MutateAuditForTest(idx int, detail map[string]string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.audit[idx].Detail = detail
}
