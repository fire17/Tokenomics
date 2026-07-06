package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"tokenomics/internal/ca"
	"tokenomics/internal/store"
)

// denyErrStore embeds store.Store and forces IsCertDenylisted to fail. requireAgent
// only calls IsCertDenylisted (plus the injected agentID, not the store), so the
// embedded seeded Store covers any incidental call while this override drives the
// fault path.
type denyErrStore struct {
	store.Store
	err error
}

func (d denyErrStore) IsCertDenylisted(context.Context, string) (bool, error) {
	return false, d.err
}

// TestRequireAgentDenylistFailOpenLogs proves the per-request denylist re-check
// fails open on a store fault but logs the CN + serial + error rather than
// swallowing it — the previously-silent `if deny, _ := ...` site (FIX 2).
func TestRequireAgentDenylistFailOpenLogs(t *testing.T) {
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	srv := New(Config{
		Store:   denyErrStore{Store: fx.Store, err: context.DeadlineExceeded},
		AgentID: AgentIDFunc(func(*http.Request) (string, bool) { return "dev-agent-1", true }),
		Logger:  logger,
	})

	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(0x0abc1234),
		Subject:      pkix.Name{CommonName: "dev-revoked-cn"},
	}
	r := httptest.NewRequest("GET", "/v1/inbox", nil)
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}
	w := httptest.NewRecorder()

	devID, ok := srv.requireAgent(w, r)
	if !ok {
		t.Fatalf("requireAgent ok = false, want true (fail-open on store fault); status=%d", w.Code)
	}
	if devID != "dev-agent-1" {
		t.Fatalf("devID = %q, want dev-agent-1", devID)
	}
	out := buf.String()
	for _, want := range []string{
		"denylist lookup failed in requireAgent",
		"dev-revoked-cn",
		ca.SerialHex(leaf),
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("log %q missing %q", out, want)
		}
	}
}
