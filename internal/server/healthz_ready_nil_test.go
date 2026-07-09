package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"tokenomics/internal/store"
)

// brokenApprovalsStore wraps a healthy store but fails the cheap readiness
// read (PendingApprovals), simulating an unreachable backing store while every
// other method keeps working.
type brokenApprovalsStore struct {
	store.Store
}

func (brokenApprovalsStore) PendingApprovals(context.Context) ([]store.Approval, error) {
	return nil, errors.New("backing store unreachable")
}

// TestHealthz_NilReadyDefaultsToRealStoreProbe regression-locks the nil-Ready
// half of VAL-HEALTHZ-READY-001 (dossier revamp-A1-server-plane.md gap 10:
// "healthz ready fake-true when Config.Ready nil (server.go:178)", fixed
// 7ba701a). TestB1_ReadinessProbesStore pins nil-Ready + healthy store →
// ready:true, and TestW2_ReadinessNotReadyWhenProbeFails pins injected probes
// both ways — but neither proves the nil DEFAULT is a genuine probe rather
// than a hardcoded true. This does: nil Config.Ready + a failing store must
// report ready:false.
func TestHealthz_NilReadyDefaultsToRealStoreProbe(t *testing.T) {
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))

	readReady := func(srv *Server) (int, bool) {
		w := doB1(srv, "GET", "/v1/healthz", nil, "", "")
		var hb struct {
			Ready bool `json:"ready"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &hb); err != nil {
			t.Fatalf("healthz body: %v", err)
		}
		return w.Code, hb.Ready
	}

	// Ready nil + failing store: the default probe must surface the failure.
	// Before 7ba701a this returned a fake ready:true.
	down := New(Config{
		Store: brokenApprovalsStore{fx.Store}, Auth: HeaderAuth,
		AgentID: HeaderAgentID, Logger: quiet,
	})
	if code, ready := readReady(down); code != http.StatusOK || ready {
		t.Fatalf("nil Ready + failing store: healthz = code %d ready=%v, want 200 ready=false", code, ready)
	}

	// Ready nil + healthy store: same default probe reports ready:true.
	up := New(Config{Store: fx.Store, Auth: HeaderAuth, AgentID: HeaderAgentID, Logger: quiet})
	if code, ready := readReady(up); code != http.StatusOK || !ready {
		t.Fatalf("nil Ready + healthy store: healthz = code %d ready=%v, want 200 ready=true", code, ready)
	}
}
