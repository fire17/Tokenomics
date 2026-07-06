package enroll

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"tokenomics/internal/ca"
)

// enrollHandler is a minimal server-side enroll endpoint for the client test: it
// issues a cert from a test CA over the posted CSR and returns a Response. hit
// records whether the /v1/enroll body was ever received (the no-TOFU proof).
func enrollHandler(t *testing.T, c *ca.CA, hit *int32) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/enroll", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(hit, 1)
		var req Request
		_ = json.NewDecoder(r.Body).Decode(&req)
		pub, err := parseCSRPub(req.CSR)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		certPEM, _, _, err := c.Issue(pub, "dev-server-authoritative", 30, time.Now())
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		_ = json.NewEncoder(w).Encode(Response{
			Cert: string(certPEM), CA: string(c.CertPEM()),
			DevID: "dev-server-authoritative", VersionFloor: 7,
		})
	})
	return mux
}

func TestEnroll_HappyPath(t *testing.T) {
	c, _ := ca.New()
	var hit int32
	ts := httptest.NewTLSServer(enrollHandler(t, c, &hit))
	defer ts.Close()

	pin := spkiSHA256(ts.Certificate())
	id, err := Enroll(context.Background(), Options{
		ServerURL: ts.URL, Token: "tok-123", PinSPKI: pin, Name: "laptop",
	})
	if err != nil {
		t.Fatalf("enroll: %v", err)
	}
	if id.DevID != "dev-server-authoritative" {
		t.Fatalf("dev_id = %q, want server-authoritative value", id.DevID)
	}
	if id.VersionFloor != 7 {
		t.Fatalf("version_floor = %d, want 7", id.VersionFloor)
	}
	if len(id.CertPEM) == 0 || len(id.KeyPEM) == 0 {
		t.Fatal("missing cert or key")
	}
	if atomic.LoadInt32(&hit) != 1 {
		t.Fatalf("server hit %d times, want 1", hit)
	}
}

func TestEnroll_PinMismatch_TokenNeverSent(t *testing.T) {
	c, _ := ca.New()
	var hit int32
	ts := httptest.NewTLSServer(enrollHandler(t, c, &hit))
	defer ts.Close()

	// Pin a DIFFERENT SPKI than the live server presents → handshake must abort
	// before the request body (and thus the token) is transmitted.
	_, err := Enroll(context.Background(), Options{
		ServerURL: ts.URL, Token: "secret-token-abc", PinSPKI: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", Name: "laptop",
	})
	if err == nil {
		t.Fatal("enroll succeeded despite pin mismatch")
	}
	if atomic.LoadInt32(&hit) != 0 {
		t.Fatalf("rogue server received the request (%d hits) — token was transmitted despite pin mismatch", hit)
	}
}

func TestEnroll_RequiresPin(t *testing.T) {
	_, err := Enroll(context.Background(), Options{ServerURL: "https://x", Token: "t", PinSPKI: ""})
	if err == nil {
		t.Fatal("enroll without --pin succeeded; want refusal (no TOFU)")
	}
}

func TestGenerateCSR_RoundTrip(t *testing.T) {
	keyPEM, csrPEM, err := GenerateCSR("cn")
	if err != nil {
		t.Fatal(err)
	}
	if len(keyPEM) == 0 || len(csrPEM) == 0 {
		t.Fatal("empty key or csr")
	}
	if _, err := parseCSRPub(string(csrPEM)); err != nil {
		t.Fatalf("csr does not parse: %v", err)
	}
}

func TestSaveLoad_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	id := &Identity{
		DevID: "dev-1", VersionFloor: 3, ServerSPKI: "pin",
		CertPEM: []byte("cert"), KeyPEM: []byte("key"), CAPEM: []byte("ca"),
	}
	if err := id.Save(dir); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.DevID != "dev-1" || got.VersionFloor != 3 {
		t.Fatalf("loaded = %+v", got)
	}
	if string(got.CertPEM) != "cert" || string(got.KeyPEM) != "key" {
		t.Fatal("cert/key not round-tripped")
	}
}
