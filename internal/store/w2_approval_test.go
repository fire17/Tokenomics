package store

import (
	"context"
	"testing"
)

// TestW2_ResolveApproval_WithinWindowSucceeds completes VAL-APPROVAL-EXPIRY-001:
// the B1 suite (TestResolveApproval_ExpiredCoSignRefused + server 409) pins the
// EXPIRED-reject half; this pins the positive half — a fresh approval (default
// ApprovalTTL, well within window) accepts a DISTINCT co-sign and the op reaches
// the "approved" terminal state, so the freshness gate can never harden into a
// blanket reject that would also pass a one-sided test. store.go:183, configs.go:261.
func TestW2_ResolveApproval_WithinWindowSucceeds(t *testing.T) {
	fx, err := Seed()
	if err != nil {
		t.Fatal(err)
	}
	s := fx.Store
	ctx := context.Background()

	fresh, err := s.CreateApproval(ctx, Approval{Kind: OpFreeze, ApprovedBy: "init-1"})
	if err != nil {
		t.Fatal(err)
	}
	if fresh.ExpiresAt.IsZero() {
		t.Fatal("CreateApproval did not stamp a default ExpiresAt (within-window premise broken)")
	}

	// A DISTINCT co-signer approving inside the TTL window completes the mutation.
	got, err := s.ResolveApproval(ctx, fresh.ID, "cosigner-2", "approve")
	if err != nil {
		t.Fatalf("within-window co-sign = %v, want nil (the op must take effect)", err)
	}
	if got.State != "approved" {
		t.Fatalf("within-window co-sign state = %q, want \"approved\"", got.State)
	}
}
