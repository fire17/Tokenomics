package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestResolveApproval_ExpiredCoSignRefused proves the four-eyes freshness gate
// (revamp B1): CreateApproval stamps a default ExpiresAt (ApprovalTTL), and a
// co-sign that lands after ExpiresAt is refused with ErrApprovalExpired before
// the op takes effect. A zero ExpiresAt means "no expiry" (migration-safe).
func TestResolveApproval_ExpiredCoSignRefused(t *testing.T) {
	fx, err := Seed()
	if err != nil {
		t.Fatal(err)
	}
	s := fx.Store
	ctx := context.Background()

	// Default TTL is stamped on create when the caller supplies no ExpiresAt.
	fresh, err := s.CreateApproval(ctx, Approval{Kind: OpFreeze, ApprovedBy: "init-1"})
	if err != nil {
		t.Fatal(err)
	}
	if fresh.ExpiresAt.IsZero() {
		t.Fatal("CreateApproval did not stamp a default ExpiresAt")
	}
	if got := fresh.ExpiresAt.Sub(fresh.CreatedAt); got != ApprovalTTL {
		t.Fatalf("default TTL = %v, want %v", got, ApprovalTTL)
	}

	// An approval already past its (explicit, non-zero) ExpiresAt refuses a
	// distinct co-sign — the stale op must not take effect.
	// Absolute past instant (before the store's clock, pinned or real) so the row
	// is unambiguously expired regardless of the seeded test clock.
	stale, err := s.CreateApproval(ctx, Approval{
		Kind:       OpFreeze,
		ApprovedBy: "init-2",
		ExpiresAt:  time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveApproval(ctx, stale.ID, "cosigner", "approve"); !errors.Is(err, ErrApprovalExpired) {
		t.Fatalf("approve expired = %v, want ErrApprovalExpired", err)
	}
	// Still pending (the failed approve consumed nothing) and still rejectable —
	// reject clears a stale queue entry and is not blocked by expiry.
	if _, err := s.ResolveApproval(ctx, stale.ID, "cosigner", "reject"); err != nil {
		t.Fatalf("reject expired = %v, want nil (reject is not expiry-gated)", err)
	}
}
