package server_test

// Real-mTLS friend-control transcript (RES-FRIEND): the request→accept→unfriend
// lifecycle over client-cert-authenticated POST /v1/outbox, with the actor
// bound to the mTLS CN even when every client-controllable field claims another
// identity (VAL-FRIEND-001/005/006/007 on the mTLS surface).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"

	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

func postFriendMTLS(t *testing.T, h *agentHarness, dev string, env []byte) (int, string) {
	t.Helper()
	req, err := http.NewRequest("POST", h.baseURL+"/v1/outbox", bytes.NewReader(env))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client(dev).Do(req)
	if err != nil {
		t.Fatalf("mTLS POST /v1/outbox as %s: %v", dev, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func friendEnvelope(t *testing.T, claimedDev, action, peer string) []byte {
	t.Helper()
	frame := json.RawMessage(`{"schema_version":"1","action":"` + action + `","peer":"` + peer + `"}`)
	env, err := json.Marshal(wire.Envelope{Kind: wire.KindFriendMsg, DevID: claimedDev, Body: frame})
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func TestFriendMsg_MTLS_LifecycleAndIdentityBinding(t *testing.T) {
	h := newAgentHarness(t)
	ctx := context.Background()

	// No client cert → the friend-control surface is unreachable at all.
	req, _ := http.NewRequest("POST", h.baseURL+"/v1/outbox",
		bytes.NewReader(friendEnvelope(t, "", "request", "dev-bob")))
	if resp, err := h.noCert.Do(req); err == nil {
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("no-cert friend-msg = %d, want 401 (or handshake refusal)", resp.StatusCode)
		}
	}

	// dev-alice's CERT sends a request whose envelope claims dev-mallory: the
	// edge must key to the cert CN, never the claim (VAL-FRIEND-007).
	if code, body := postFriendMTLS(t, h, "dev-alice", friendEnvelope(t, "dev-mallory", "request", "dev-bob")); code != http.StatusAccepted {
		t.Fatalf("request = %d %s, want 202", code, body)
	}
	e, err := h.fx.Store.FriendEdge(ctx, "dev-alice", "dev-bob")
	if err != nil || e.State != store.EdgeStatePending || e.RequestedBy != "dev-alice" {
		t.Fatalf("edge after mTLS request = %+v err=%v, want pending requested_by dev-alice", e, err)
	}
	if _, err := h.fx.Store.FriendEdge(ctx, "dev-mallory", "dev-bob"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("claimed identity dev-mallory produced an edge")
	}

	// dev-bob's cert accepts — legal ONLY because the request was attributed to
	// alice's cert identity (a mallory-keyed request would leave bob request-less).
	if code, body := postFriendMTLS(t, h, "dev-bob", friendEnvelope(t, "", "accept", "dev-alice")); code != http.StatusAccepted {
		t.Fatalf("accept = %d %s, want 202", code, body)
	}
	if e, _ = h.fx.Store.FriendEdge(ctx, "dev-alice", "dev-bob"); e.State != store.EdgeStateAccepted {
		t.Fatalf("edge after accept = %+v, want accepted", e)
	}

	// Illegal from the current state → 409, unmutated (VAL-FRIEND-006).
	if code, _ := postFriendMTLS(t, h, "dev-bob", friendEnvelope(t, "", "accept", "dev-alice")); code != http.StatusConflict {
		t.Fatalf("re-accept = %d, want 409", code)
	}
	if e, _ = h.fx.Store.FriendEdge(ctx, "dev-alice", "dev-bob"); e.State != store.EdgeStateAccepted {
		t.Fatalf("edge changed by illegal action: %+v", e)
	}

	// unfriend completes the request→accept→unfriend transcript (VAL-FRIEND-005).
	if code, _ := postFriendMTLS(t, h, "dev-alice", friendEnvelope(t, "", "unfriend", "dev-bob")); code != http.StatusAccepted {
		t.Fatal("unfriend refused")
	}
	if _, err := h.fx.Store.FriendEdge(ctx, "dev-alice", "dev-bob"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("edge after unfriend: err=%v, want ErrNotFound", err)
	}

	// The whole lifecycle stored ZERO chat rows on any thread (VAL-FRIEND-001):
	// the authoritative inbox pull for both devs is empty.
	for _, dev := range []string{"dev-alice", "dev-bob"} {
		page, _, err := h.db.Since(ctx, dev, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) != 0 {
			t.Fatalf("%s inbox has %d rows after friend-control traffic, want 0", dev, len(page))
		}
	}
}
