package server_test

// Real-mTLS offboarding proof (VAL-FRIEND-015 deny half + purge, over the
// production identity path): a dev holding a valid client cert reads its
// authoritative edge set, an admin revokes the dev via POST
// /v1/devs/{id}/revoke, and the SAME cert is then refused per request
// (denylisted serial → 403) while every peer's edge read no longer shows the
// revoked dev. The handshake-level denylist twin against the real binary lives
// in cmd/tokenomicsd (denylistVerifier + friend-edge integration test).

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"tokenomics/internal/ca"
	"tokenomics/internal/server"
	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

func TestRevokeDev_MTLSCertDeniedAfterRevoke(t *testing.T) {
	ctx := context.Background()
	mem, err := store.New()
	if err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := server.New(server.Config{
		Store:   mem,
		AgentID: server.MTLSAgentID,
		Auth:    server.HeaderAuth,
		Logger:  quiet,
	})
	tca := newTestCA(t)
	ts, clientFor, _, serverPool := startMTLS(t, srv, tca)

	// Mint alice's cert ONCE so its serial can be recorded server-side (what
	// the enroll flow's PutCert does), then pin a client to that exact cert.
	aliceCert := tca.clientCert(t, "dev-alice")
	leaf, err := x509.ParseCertificate(aliceCert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	serial := ca.SerialHex(leaf)
	aliceClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				Certificates: []tls.Certificate{aliceCert},
				RootCAs:      serverPool,
				MinVersion:   tls.VersionTLS12,
			},
		},
	}

	if _, err := mem.CreateDev(ctx, store.Dev{DevID: "dev-alice", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if err := mem.PutCert(ctx, store.DeviceCert{Serial: serial, DevID: "dev-alice"}); err != nil {
		t.Fatal(err)
	}
	// Server-applied relations: alice↔bob accepted; carol has blocked alice.
	steps := []struct {
		actor, peer string
		act         store.FriendAction
	}{
		{"dev-alice", "dev-bob", store.FriendActRequest},
		{"dev-bob", "dev-alice", store.FriendActAccept},
		{"dev-carol", "dev-alice", store.FriendActBlock},
	}
	for _, s := range steps {
		if _, err := mem.ApplyFriendAction(ctx, s.actor, s.peer, s.act); err != nil {
			t.Fatalf("apply %s %s→%s: %v", s.act, s.actor, s.peer, err)
		}
	}

	friends := func(c *http.Client) (int, []wire.FriendEdge) {
		t.Helper()
		resp, err := c.Get(ts.URL + "/v1/friends")
		if err != nil {
			t.Fatalf("GET /v1/friends: %v", err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var fr wire.FriendsResponse
		if resp.StatusCode == http.StatusOK {
			if err := json.Unmarshal(b, &fr); err != nil {
				t.Fatalf("friends body %q: %v", b, err)
			}
		}
		return resp.StatusCode, fr.Edges
	}

	// Pre-revoke: the cert works and the authoritative read shows the edge.
	code, edges := friends(aliceClient)
	if code != http.StatusOK || len(edges) != 1 || edges[0].PeerID != "dev-bob" || edges[0].State != "accepted" {
		t.Fatalf("pre-revoke read = %d %+v, want 200 [dev-bob accepted]", code, edges)
	}

	// Revoke over the real route (admin principal via HeaderAuth on the mTLS
	// transport, the same pattern the other admin-route tests use).
	req, _ := http.NewRequest("POST", ts.URL+"/v1/devs/dev-alice/revoke", nil)
	req.Header.Set("X-Dev-Role", "Owner")
	req.Header.Set("X-Dev-Sub", "owner-1")
	resp, err := clientFor("admin-op").Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke = %d %s", resp.StatusCode, body)
	}

	// The SAME cert is now refused per request — the revoked serial is denied
	// even on an already-established connection (requireAgent re-check).
	code, _ = friends(aliceClient)
	if code != http.StatusForbidden {
		t.Fatalf("post-revoke read with revoked cert = %d, want 403", code)
	}

	// Peers' authoritative reads no longer show the revoked dev; carol's block
	// row is gone too (blocked-role purge visible to the blocker).
	code, edges = friends(clientFor("dev-bob"))
	if code != http.StatusOK || len(edges) != 0 {
		t.Fatalf("bob post-revoke read = %d %+v, want 200 with no rows", code, edges)
	}
	code, edges = friends(clientFor("dev-carol"))
	if code != http.StatusOK || len(edges) != 0 {
		t.Fatalf("carol post-revoke read = %d %+v, want 200 with no rows (block purged)", code, edges)
	}
}
