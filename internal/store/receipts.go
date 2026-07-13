package store

import (
	"context"
	"encoding/json"
	"time"
)

// Issued savings receipts + their audit-chain anchor (mission-003, VAL-RCPT-*).
//
// RULED (D-001 / FORK-3): receipts are ANCHORED into the hash-chained audit log
// rather than signed — the anchor's audit entry carries the SHA-256 of the
// receipt's canonical bytes, so tamper is provable via the chain with zero new
// key custody. The ReceiptAnchor shape is UPGRADE-ADDITIVE by contract
// (VAL-RCPT-006): a future real signature is a NEW sibling field next to
// `anchor`, never a reshape of it.
//
// Scaffolded by W-FOUND; W-RCPT owns the artifact math (measured-only figures),
// canonical serialization, the verify surface, and the taint disclosure.

// ReceiptAnchor ties a receipt's canonical bytes to one audit-chain entry.
type ReceiptAnchor struct {
	Algo      string `json:"algo"`       // "sha256+auditchain"
	SHA256    string `json:"sha256"`     // hex SHA-256 of the canonical receipt bytes
	AuditSeq  int64  `json:"audit_seq"`  // the anchoring audit entry's sequence
	EntryHash string `json:"entry_hash"` // the anchoring entry's chain hash
}

// Receipt is one issued, persisted savings receipt. Body is the canonical
// artifact bytes VERBATIM (the exact bytes the anchor's SHA-256 covers — the
// store never re-serializes them, which would break hash recomputation).
type Receipt struct {
	ID        string          `json:"id"`
	From      time.Time       `json:"from"`
	To        time.Time       `json:"to"`
	Body      json.RawMessage `json:"body"`
	Anchor    ReceiptAnchor   `json:"anchor"`
	CreatedBy string          `json:"created_by,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
}

// PutReceipt stores an issued receipt, minting an id when absent. Body is
// required (an anchored receipt with no bytes is meaningless).
func (m *Memory) PutReceipt(ctx context.Context, r Receipt) (Receipt, error) {
	if len(r.Body) == 0 {
		return Receipt{}, errRequired("receipt body")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.ID == "" {
		r.ID = m.nextID("rcpt")
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = m.now()
	}
	cp := r
	cp.Body = append(json.RawMessage(nil), r.Body...)
	if _, exists := m.receipts[r.ID]; !exists {
		m.receiptOrder = append(m.receiptOrder, r.ID)
	}
	m.receipts[r.ID] = &cp
	return r, nil
}

// Receipt returns one issued receipt by id, or ErrNotFound.
func (m *Memory) Receipt(ctx context.Context, id string) (Receipt, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.receipts[id]
	if !ok {
		return Receipt{}, ErrNotFound
	}
	return *r, nil
}

// Receipts lists issued receipts in issue order.
func (m *Memory) Receipts(ctx context.Context) ([]Receipt, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Receipt, 0, len(m.receiptOrder))
	for _, id := range m.receiptOrder {
		if r, ok := m.receipts[id]; ok {
			out = append(out, *r)
		}
	}
	return out, nil
}
