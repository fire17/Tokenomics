package store

import (
	"context"
	"crypto/ed25519"
	"testing"
)

func TestSeed_Deterministic(t *testing.T) {
	a, err := Seed()
	if err != nil {
		t.Fatal(err)
	}
	b, err := Seed()
	if err != nil {
		t.Fatal(err)
	}
	h1, _ := a.Store.VersionHistogram(context.Background())
	h2, _ := b.Store.VersionHistogram(context.Background())
	if h1.ETag != h2.ETag {
		t.Fatalf("histogram ETag not deterministic: %q vs %q", h1.ETag, h2.ETag)
	}
	if h1.Total != 5 {
		t.Fatalf("total = %d, want 5", h1.Total)
	}
}

func TestBlobCipher_RoundTrip(t *testing.T) {
	c, err := newBlobCipher(mustKey())
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte("secret skill body")
	ct, err := c.seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if string(ct) == string(plain) {
		t.Fatal("ciphertext equals plaintext")
	}
	got, err := c.open(ct)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(plain) {
		t.Fatalf("open = %q, want %q", got, plain)
	}
	// Tamper → auth failure.
	ct[len(ct)-1] ^= 0xff
	if _, err := c.open(ct); err == nil {
		t.Fatal("tampered ciphertext opened without error")
	}
}

func TestFourEyes_SelfApprovalRefused(t *testing.T) {
	fx, _ := Seed()
	ctx := context.Background()
	appr, _ := fx.Store.CreateApproval(ctx, Approval{Kind: OpOrgDefaultClear, ApprovedBy: "alice"})
	if _, err := fx.Store.ResolveApproval(ctx, appr.ID, "alice", "approve"); err != ErrSelfApproval {
		t.Fatalf("self-approve err = %v, want ErrSelfApproval", err)
	}
	got, err := fx.Store.ResolveApproval(ctx, appr.ID, "bob", "approve")
	if err != nil {
		t.Fatalf("distinct approve err = %v", err)
	}
	if got.State != "approved" || got.Approved2By != "bob" {
		t.Fatalf("resolved = %+v, want approved by bob", got)
	}
	// Re-resolving an approved op is refused.
	if _, err := fx.Store.ResolveApproval(ctx, appr.ID, "carol", "approve"); err != ErrAlreadyResolved {
		t.Fatalf("re-resolve err = %v, want ErrAlreadyResolved", err)
	}
}

func TestOrgDefault_SetAndClear(t *testing.T) {
	fx, _ := Seed()
	ctx := context.Background()
	cfg, _ := fx.Store.Config(ctx, "cfg-baseline")
	rev := cfg.Revs[0].Rev

	// set via approval
	a1, _ := fx.Store.CreateApproval(ctx, Approval{Kind: OpOrgDefaultSet, ApprovedBy: "alice", Payload: map[string]string{"config_id": "cfg-baseline", "rev": rev}})
	if _, err := fx.Store.ResolveApproval(ctx, a1.ID, "bob", "approve"); err != nil {
		t.Fatal(err)
	}
	cid, gotRev, ok, _ := fx.Store.OrgDefault(ctx)
	if !ok || cid != "cfg-baseline" || gotRev != rev {
		t.Fatalf("org default = %s/%s ok=%v", cid, gotRev, ok)
	}

	// clear via approval
	a2, _ := fx.Store.CreateApproval(ctx, Approval{Kind: OpOrgDefaultClear, ApprovedBy: "alice"})
	if _, err := fx.Store.ResolveApproval(ctx, a2.ID, "bob", "approve"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := fx.Store.OrgDefault(ctx); ok {
		t.Fatal("org default still set after clear")
	}
}

func TestSuggestionAccept_WritesDraft_RejectNone(t *testing.T) {
	fx, _ := Seed()
	ctx := context.Background()
	rev, err := fx.Store.AcceptSuggestion(ctx, "sug-1", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if rev.Rec == nil || rev.Rec.ID != "auto-compaction" || !rev.Draft {
		t.Fatalf("draft rev = %+v", rev)
	}
	// Re-accept refused.
	if _, err := fx.Store.AcceptSuggestion(ctx, "sug-1", "admin"); err != ErrAlreadyResolved {
		t.Fatalf("re-accept err = %v", err)
	}
	// reject writes no draft.
	if err := fx.Store.RejectSuggestion(ctx, "sug-2", "admin"); err != nil {
		t.Fatal(err)
	}
	cfgs, _ := fx.Store.Configs(ctx)
	for _, c := range cfgs {
		for _, r := range c.Revs {
			if r.Rec != nil && r.Rec.ID == "codex-bulk" {
				t.Fatal("reject created a draft")
			}
		}
	}
}

func TestReleaseSignature_Verifies(t *testing.T) {
	fx, _ := Seed()
	rel, err := fx.Store.Release(context.Background(), "1.5.0")
	if err != nil {
		t.Fatal(err)
	}
	msg := ReleaseSigMessage(rel.Version, rel.SHA256, rel.Ring)
	if !ed25519.Verify(fx.RootPub, msg, rel.Sig) {
		t.Fatal("seeded release sig does not verify against ROOT pub")
	}
}

func TestScaleDevs(t *testing.T) {
	fx, _ := Seed()
	fx.ScaleDevs(500)
	devs, _ := fx.Store.Devs(context.Background())
	if len(devs) < 500 {
		t.Fatalf("scaled fleet = %d, want ≥500", len(devs))
	}
	h, _ := fx.Store.VersionHistogram(context.Background())
	sum := 0
	for _, b := range h.Buckets {
		sum += b.Count
	}
	if sum != h.Total || h.Total != len(devs) {
		t.Fatalf("histogram sum %d total %d devs %d mismatch", sum, h.Total, len(devs))
	}
}
