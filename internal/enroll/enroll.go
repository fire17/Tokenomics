package enroll

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Request is the POST /v1/enroll body. Token is the single-use enrollment token.
// Name is a client-supplied friendly label — it is NOT the identity: the server
// generates the opaque dev_id and ignores any client-asserted id (RES-15). CSR is
// a PEM-encoded CertificateRequest carrying the device's ed25519 public key.
type Request struct {
	Token string `json:"token"`
	Name  string `json:"name,omitempty"`
	CSR   string `json:"csr"`
	// DevID is accepted but IGNORED — a client cannot assert its own identity.
	// It exists only so the "ignores client value" guarantee is directly testable.
	DevID string `json:"dev_id,omitempty"`
}

// Response is the POST /v1/enroll reply. Cert is the issued 30d leaf PEM; CA is
// the issuer PEM; DevID is the server-authoritative opaque id; ServerSPKI is the
// server's own SPKI pin (echoed for the agent's records); RootPub is the ROOT
// ed25519 verify key-set pinned for release/trust signatures; VersionFloor is the
// anti-replay seed (server-current DesiredState Version) the agent persists.
type Response struct {
	Cert         string   `json:"cert"`
	CA           string   `json:"ca"`
	DevID        string   `json:"dev_id"`
	ServerSPKI   string   `json:"server_spki"`
	RootPub      [][]byte `json:"root_pub,omitempty"`
	VersionFloor uint64   `json:"version_floor"`
}

// RenewRequest is the POST /v1/renew body — a fresh CSR only. The caller is
// authenticated by its CURRENT mTLS cert, so no token is present (ADR-S7).
type RenewRequest struct {
	CSR string `json:"csr"`
}

// RenewResponse is the POST /v1/renew reply: a fresh 30d cert on the SAME dev_id
// plus the current version_floor.
type RenewResponse struct {
	Cert         string `json:"cert"`
	CA           string `json:"ca"`
	DevID        string `json:"dev_id"`
	VersionFloor uint64 `json:"version_floor"`
}

// Identity is the persisted device identity produced by a successful enroll.
type Identity struct {
	DevID        string `json:"dev_id"`
	VersionFloor uint64 `json:"version_floor"`
	ServerSPKI   string `json:"server_spki"`
	CertPEM      []byte `json:"-"`
	KeyPEM       []byte `json:"-"`
	CAPEM        []byte `json:"-"`
}

// Options parameterizes the agent enroll client.
type Options struct {
	ServerURL string        // https base URL of the control plane
	Token     string        // single-use enrollment token
	PinSPKI   string        // REQUIRED out-of-band server SPKI (base64 sha256); no TOFU
	Name      string        // friendly device label (server ignores it as identity)
	Timeout   time.Duration // per-request timeout (0 → 15s)
}

// ErrPinMismatch is returned (wrapped) when the live server's SPKI does not match
// the out-of-band --pin. The handshake is aborted, so the token is never sent.
var ErrPinMismatch = errors.New("enroll: server SPKI does not match the out-of-band pin")

// GenerateCSR mints a fresh ed25519 device key and a PEM CSR binding it to
// commonName (a placeholder; the server assigns the real dev_id). It returns the
// key (PEM PKCS8) and the CSR PEM.
func GenerateCSR(commonName string) (keyPEM, csrPEM []byte, err error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.CertificateRequest{Subject: pkix.Name{CommonName: commonName}}
	der, err := x509.CreateCertificateRequest(rand.Reader, tmpl, priv)
	if err != nil {
		return nil, nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, nil, err
	}
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	csrPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
	return keyPEM, csrPEM, nil
}

// pinnedClient builds an https client that verifies the server leaf SPKI equals
// pin during the TLS handshake — BEFORE any request body is written. A mismatch
// fails VerifyConnection, so the handshake never completes and the token bytes
// are never transmitted (the no-TOFU guarantee, ADR-S30). An empty pin is refused.
func pinnedClient(pin string, clientCert *tls.Certificate, timeout time.Duration) (*http.Client, error) {
	if strings.TrimSpace(pin) == "" {
		return nil, errors.New("enroll: --pin is required (server SPKI must be pinned out-of-band; no trust-on-first-use)")
	}
	tlsCfg := &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true, // #nosec G402 -- SPKI pinning: VerifyConnection below enforces the out-of-band pin (stronger than PKI name validation); a mismatch aborts the handshake
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("enroll: server presented no certificate")
			}
			got := spkiSHA256(cs.PeerCertificates[0])
			if subtleMismatch(got, pin) {
				return fmt.Errorf("%w (got %s, want %s)", ErrPinMismatch, got, pin)
			}
			return nil
		},
	}
	if clientCert != nil {
		tlsCfg.Certificates = []tls.Certificate{*clientCert}
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: &http.Transport{TLSClientConfig: tlsCfg},
	}, nil
}

// Client builds the production dev-agent HTTPS client from an enrolled
// identity: TLS 1.3 minimum, the server SPKI pinned to the enrolled pin
// (no TOFU), and the device cert presented for mTLS. ALL post-enroll
// dev-agent traffic (sync, verify-release, renew, report push) must ride
// this client. An identity missing its pin or cert/key material is an
// ERROR — never a silent downgrade to an unpinned transport (VAL-SEC-001/002).
func (id *Identity) Client(timeout time.Duration) (*http.Client, error) {
	if len(id.CertPEM) == 0 || len(id.KeyPEM) == 0 {
		return nil, errors.New("enroll: identity is missing cert/key material (re-enroll)")
	}
	pair, err := tls.X509KeyPair(id.CertPEM, id.KeyPEM)
	if err != nil {
		return nil, fmt.Errorf("enroll: load device keypair: %w", err)
	}
	return pinnedClient(id.ServerSPKI, &pair, timeout)
}

// Enroll runs the full agent-side enrollment against opts.ServerURL: pin the SPKI,
// generate the device key + CSR, POST /v1/enroll, and return the issued Identity.
// If the pin does not match, it fails before sending the token.
func Enroll(ctx context.Context, opts Options) (*Identity, error) {
	client, err := pinnedClient(opts.PinSPKI, nil, opts.Timeout)
	if err != nil {
		return nil, err
	}
	keyPEM, csrPEM, err := GenerateCSR(opts.Name)
	if err != nil {
		return nil, err
	}
	reqBody, _ := json.Marshal(Request{Token: opts.Token, Name: opts.Name, CSR: string(csrPEM)})
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(opts.ServerURL, "/")+"/v1/enroll", bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err // includes the pin-mismatch handshake failure (token NOT sent)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("enroll: server rejected enrollment: %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	var er Response
	if err := json.Unmarshal(body, &er); err != nil {
		return nil, fmt.Errorf("enroll: decode response: %w", err)
	}
	if er.DevID == "" || er.Cert == "" {
		return nil, errors.New("enroll: server response missing dev_id or cert")
	}
	return &Identity{
		DevID:        er.DevID,
		VersionFloor: er.VersionFloor,
		ServerSPKI:   er.ServerSPKI,
		CertPEM:      []byte(er.Cert),
		KeyPEM:       keyPEM,
		CAPEM:        []byte(er.CA),
	}, nil
}

// Save writes the identity under dir with 0600 files: dev.crt, dev.key, ca.crt,
// and identity.json (dev_id + version_floor + server_spki — the anti-replay seed
// persisted 0600 per VAL-ENROLL-005). dir is created 0700 if absent.
func (id *Identity) Save(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	writes := []struct {
		name string
		data []byte
	}{
		{"dev.key", id.KeyPEM},
		{"dev.crt", id.CertPEM},
		{"ca.crt", id.CAPEM},
	}
	for _, w := range writes {
		if len(w.data) == 0 {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, w.name), w.data, 0o600); err != nil {
			return err
		}
	}
	meta, _ := json.MarshalIndent(id, "", "  ")
	return os.WriteFile(filepath.Join(dir, "identity.json"), meta, 0o600)
}

// Load reads a persisted identity back from dir (the anti-replay floor and the
// cert/key an agent presents to renew).
func Load(dir string) (*Identity, error) {
	meta, err := os.ReadFile(filepath.Join(dir, "identity.json"))
	if err != nil {
		return nil, err
	}
	var id Identity
	if err := json.Unmarshal(meta, &id); err != nil {
		return nil, err
	}
	id.CertPEM, _ = os.ReadFile(filepath.Join(dir, "dev.crt"))
	id.KeyPEM, _ = os.ReadFile(filepath.Join(dir, "dev.key"))
	id.CAPEM, _ = os.ReadFile(filepath.Join(dir, "ca.crt"))
	return &id, nil
}

// parseCSRPub parses a PEM CSR, checks its self-signature, and returns the public
// key it carries (the shared parse used by GenerateCSR round-trips and tests).
func parseCSRPub(csrPEM string) (any, error) {
	block, _ := pem.Decode([]byte(csrPEM))
	if block == nil {
		return nil, errors.New("enroll: not a PEM certificate request")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, err
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, err
	}
	return csr.PublicKey, nil
}

// spkiSHA256 returns base64(sha256(SubjectPublicKeyInfo)) — the pin form.
func spkiSHA256(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:])
}

// subtleMismatch reports whether two pins differ (trimmed, constant-time-ish).
func subtleMismatch(a, b string) bool {
	return strings.TrimSpace(a) != strings.TrimSpace(b)
}
