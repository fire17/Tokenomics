package server_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// testCA is a throwaway certificate authority used to mint agent client certs
// (CN = dev id) so tests can drive the /v1 agent routes over REAL mTLS.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pool *x509.CertPool
}

func newTestCA(t *testing.T) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ca key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-agent-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("ca cert: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse ca: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &testCA{cert: cert, key: key, pool: pool}
}

// clientCert mints an mTLS client certificate whose CommonName is devID.
func (ca *testCA) clientCert(t *testing.T, devID string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("client key: %v", err)
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 100))
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: devID},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatalf("client cert: %v", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// startMTLS starts h over TLS requiring & verifying client certs from ca. It
// returns the server, a factory for mTLS clients keyed by dev id, and a client
// that TRUSTS the server but presents NO client cert (to isolate the mTLS
// requirement in a negative test).
func startMTLS(t *testing.T, h http.Handler, ca *testCA) (ts *httptest.Server, clientFor func(devID string) *http.Client, noCertClient *http.Client, serverPool *x509.CertPool) {
	t.Helper()
	ts = httptest.NewUnstartedServer(h)
	ts.TLS = &tls.Config{
		ClientAuth: tls.RequireAndVerifyClientCert,
		ClientCAs:  ca.pool,
		MinVersion: tls.VersionTLS12,
	}
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)

	// A pool trusting the httptest server's own leaf so the client verifies it.
	serverPool = x509.NewCertPool()
	serverPool.AddCert(ts.Certificate())

	clientFor = func(devID string) *http.Client {
		cert := ca.clientCert(t, devID)
		return &http.Client{
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					Certificates: []tls.Certificate{cert},
					RootCAs:      serverPool,
					MinVersion:   tls.VersionTLS12,
				},
			},
		}
	}
	noCertClient = &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: serverPool, MinVersion: tls.VersionTLS12},
		},
	}
	return ts, clientFor, noCertClient, serverPool
}

// bulkClient builds a single mTLS client optimized for opening many concurrent
// held-open streams cheaply: one reused client cert (no per-connection keygen), a
// TLS session cache for resumption, HTTP/1.1 (one connection per stream, no
// per-connection stream cap), and no per-host connection limit. Used by the
// soft-cap load probe.
func bulkClient(t *testing.T, ca *testCA, serverPool *x509.CertPool) *http.Client {
	t.Helper()
	cert := ca.clientCert(t, "dev-load")
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				Certificates:       []tls.Certificate{cert},
				RootCAs:            serverPool,
				MinVersion:         tls.VersionTLS12,
				ClientSessionCache: tls.NewLRUClientSessionCache(4096),
				NextProtos:         []string{"http/1.1"},
			},
			MaxConnsPerHost:     0,
			MaxIdleConnsPerHost: 4096,
			ForceAttemptHTTP2:   false,
			// A non-nil empty TLSNextProto disables HTTP/2 entirely so each stream
			// gets its OWN connection (no per-conn stream cap that would starve the
			// 2000-stream probe).
			TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{},
		},
	}
}
