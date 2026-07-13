package store

import (
	"context"
	"testing"
	"time"
)

// VAL-AUDIT-001 (store surface): appended entries form an intact hash chain, and
// a direct mutation of a stored row's detail_json breaks verification at that row.
func TestMemoryAudit_ChainAndTamper(t *testing.T) {
	m, err := New()
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	ctx := context.Background()

	// Append N privileged-action entries.
	for i := 0; i < 5; i++ {
		if _, err := m.AppendAudit(ctx, "admin-1", "Admin", "config-rev-create", "cfg-baseline", map[string]string{"i": string(rune('a' + i))}); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	entries, _ := m.AuditEntries(ctx)
	if len(entries) != 5 {
		t.Fatalf("entries = %d, want 5", len(entries))
	}
	// Seqs are 1-based monotonic.
	for i, e := range entries {
		if e.Seq != int64(i+1) {
			t.Fatalf("entry %d seq = %d, want %d", i, e.Seq, i+1)
		}
	}
	// Untampered chain verifies clean.
	if at, ok, _ := m.VerifyAuditChain(ctx); !ok {
		t.Fatalf("clean chain reported broken at %d", at)
	}

	// Mutate one row's detail directly (simulating a DB edit of detail_json).
	m.MutateAuditForTest(2, map[string]string{"injected": "true"})
	at, ok, _ := m.VerifyAuditChain(ctx)
	if ok {
		t.Fatal("tampered audit chain verified clean")
	}
	if at != 2 {
		t.Fatalf("break reported at %d, want 2", at)
	}
}

// VAL-AUDIT-006: PurgeExpired evicts reports past the 90-day window while the
// audit chain is retained (the intentionally-unbounded compliance store).
func TestMemoryAudit_RetentionExceptsAudit(t *testing.T) {
	m, err := New()
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	ctx := context.Background()
	base := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	m.SetNow(func() time.Time { return base })

	// A device row so reports have a home; two reports — one old, one fresh.
	m.devs["dev-x"] = Dev{DevID: "dev-x"}
	old := base.Add(-100 * 24 * time.Hour) // past the 90d window
	fresh := base.Add(-1 * time.Hour)
	m.reports[repKey("dev-x", old)] = Report{DevID: "dev-x", GeneratedAt: old, ReceivedAt: old}
	m.reports[repKey("dev-x", fresh)] = Report{DevID: "dev-x", GeneratedAt: fresh, ReceivedAt: fresh}

	// An audit entry that must SURVIVE retention.
	if _, err := m.AppendAudit(ctx, "admin-1", "Admin", "rollback", "cfg-baseline:revB", nil); err != nil {
		t.Fatalf("append audit: %v", err)
	}

	purged, err := m.PurgeExpired(ctx, base, 0) // retention ≤ 0 ⇒ the 90d MaxAge default
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if purged != 1 {
		t.Fatalf("purged %d reports, want 1 (the >90d row)", purged)
	}
	if len(m.reports) != 1 {
		t.Fatalf("reports remaining = %d, want 1 (the fresh row)", len(m.reports))
	}
	if _, ok := m.reports[repKey("dev-x", fresh)]; !ok {
		t.Fatal("the fresh report was wrongly evicted")
	}
	// Audit is UNBOUNDED — untouched by retention.
	entries, _ := m.AuditEntries(ctx)
	if len(entries) != 1 {
		t.Fatalf("audit entries after purge = %d, want 1 (retained)", len(entries))
	}
}
