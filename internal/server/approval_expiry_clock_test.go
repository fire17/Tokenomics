package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/store"
)

// TestApprovalExpiry_ClockAdvance completes the VAL-APPROVAL-EXPIRY-001 Evidence
// clause on the API surface with a genuine deterministic-clock ADVANCE (the B1
// suite pins the same gate by backdating ExpiresAt; here time itself moves, as a
// real stale co-sign would experience it). A four-eyes org-default mutation is
// initiated over PUT /v1/configs/{id}/default (queued, Approval.ExpiresAt =
// CreatedAt+ApprovalTTL per internal/store/store.go:183), then:
//
//   - within window (clock +1h < 24h TTL) a DISTINCT co-sign over
//     POST /v1/approvals/{id}/approve returns 200 and the mutation COMPLETES —
//     the singleton org default actually flips to the queued rev;
//   - past window (clock advanced beyond ExpiresAt) the co-sign is rejected 409
//     "approval expired" by handleApprove (configs.go:261 gate) and the stale op
//     does NOT take effect — the org default is unchanged.
func TestApprovalExpiry_ClockAdvance(t *testing.T) {
	fx, err := store.Seed()
	if err != nil {
		t.Fatal(err)
	}
	// Re-pin the fixture clock through a mutable instant so the test can advance
	// time deterministically (the TOKENOMICS_NOW discipline, via the store's
	// SetNow seam — the server plane has no env clock).
	base := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC) // the fixture's seeded instant
	now := base
	fx.Store.SetNow(func() time.Time { return now })

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(Config{Store: fx.Store, Auth: HeaderAuth, AgentID: HeaderAgentID, Logger: quiet})
	ctx := context.Background()

	// The seeded fixture ships cfg-baseline with two revs and revB as org default;
	// the queued mutation flips it to revA so completion is observable.
	cfg, err := fx.Store.Config(ctx, "cfg-baseline")
	if err != nil {
		t.Fatal(err)
	}
	revA := cfg.Revs[0].Rev
	// Premise: the queued mutation's rev is not already the org default, so
	// completion (and non-completion) are both observable.
	if id, rev, ok, _ := fx.Store.OrgDefault(ctx); ok && id == "cfg-baseline" && rev == revA {
		t.Fatalf("seed premise broken: org default already (cfg-baseline,%s)", revA)
	}

	owner := map[string]string{"X-Dev-Sub": "owner-1", "X-Dev-Role": "Owner"}
	cosigner := map[string]string{"X-Dev-Sub": "cosigner-2", "X-Dev-Role": "Approver"}
	initiate := func() string {
		w := doB1(srv, "PUT", "/v1/configs/cfg-baseline/default", owner, "", `{"rev":"`+revA+`"}`)
		if w.Code != http.StatusAccepted {
			t.Fatalf("initiate = %d, want 202 (body %s)", w.Code, w.Body.String())
		}
		var resp struct {
			ApprovalID string `json:"approval_id"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.ApprovalID == "" {
			t.Fatalf("initiate body %s: %v", w.Body.String(), err)
		}
		return resp.ApprovalID
	}

	// ---- Expired half: seed at base, advance PAST ExpiresAt, co-sign → 409 ----
	staleID := initiate()
	appr, err := fx.Store.Approval(ctx, staleID)
	if err != nil {
		t.Fatal(err)
	}
	if want := appr.CreatedAt.Add(store.ApprovalTTL); !appr.ExpiresAt.Equal(want) {
		t.Fatalf("ExpiresAt = %v, want CreatedAt+ApprovalTTL %v", appr.ExpiresAt, want)
	}
	now = appr.ExpiresAt.Add(time.Minute) // the clock moves; the approval goes stale
	w := doB1(srv, "POST", "/v1/approvals/"+staleID+"/approve", cosigner, "", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("expired co-sign = %d, want 409 (body %s)", w.Code, w.Body.String())
	}
	if body := w.Body.String(); !strings.Contains(body, "approval expired") {
		t.Fatalf("expired co-sign body = %s, want expiry rejection", body)
	}
	if id, rev, ok, _ := fx.Store.OrgDefault(ctx); ok && id == "cfg-baseline" && rev == revA {
		t.Fatalf("stale op took effect: org default flipped to (cfg-baseline,%s)", revA)
	}

	// ---- Within-window half: fresh approval, +1h, co-sign → 200 + mutation ----
	freshID := initiate()
	now = now.Add(time.Hour) // well inside the new approval's 24h window
	w = doB1(srv, "POST", "/v1/approvals/"+freshID+"/approve", cosigner, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("within-window co-sign = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"approved"`) {
		t.Fatalf("within-window body = %s, want approved state", w.Body.String())
	}
	id, rev, ok, err := fx.Store.OrgDefault(ctx)
	if err != nil || !ok {
		t.Fatalf("org default after co-sign: ok=%v err=%v", ok, err)
	}
	if id != "cfg-baseline" || rev != revA {
		t.Fatalf("mutation incomplete: org default = (%s,%s), want (cfg-baseline,%s)", id, rev, revA)
	}
}
