package ca

import (
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"time"
)

// DefaultCertDays is the issued leaf lifetime (ADR-S7: 30d cert, renew@20d).
const DefaultCertDays = 30

// devURIScheme is the URI-SAN scheme carrying the dev_id, e.g.
// "tokenomics://dev/<dev_id>". CommonName carries it too; either is authoritative.
const devURIScheme = "tokenomics"

// CA is a device certificate authority. It is safe for concurrent use (issuing
// reads only immutable fields and draws randomness from crypto/rand).
type CA struct {
	cert *x509.Certificate
	der  []byte
	key  ed25519.PrivateKey
}

// New generates a fresh ed25519 device CA with a random key.
func New() (*CA, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return newFromKey(key)
}

// NewFromSeed builds a deterministic CA from a 32-byte ed25519 seed. Tests use it
// so transcripts and pins are stable; production uses New (or a KMS-held key).
func NewFromSeed(seed []byte) (*CA, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("ca: seed must be %d bytes, got %d", ed25519.SeedSize, len(seed))
	}
	return newFromKey(ed25519.NewKeyFromSeed(seed))
}

func newFromKey(key ed25519.PrivateKey) (*CA, error) {
	// A fixed, far-future validity window keeps the CA itself stable; leaf certs
	// carry the short lifetimes. NotBefore is backdated an hour for clock skew.
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "tokenomics device CA"},
		NotBefore:             time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:              time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &CA{cert: cert, der: der, key: key}, nil
}

// CertPEM returns the CA certificate in PEM form (handed to the agent at enroll
// so it can pin the issuer for its own outbound mTLS).
func (c *CA) CertPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.der})
}

// Pool returns a CertPool containing the CA cert (for verifying peer certs).
func (c *CA) Pool() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(c.cert)
	return p
}

// Issue mints a leaf cert binding devID to pub (the device public key from its
// CSR), valid for days from now. It returns the PEM cert, the lowercase-hex
// serial (recorded by the caller so it can feed the denylist), and NotAfter.
// pub must be an ed25519 public key (the device key model).
func (c *CA) Issue(pub crypto.PublicKey, devID string, days int, now time.Time) (certPEM []byte, serial string, notAfter time.Time, err error) {
	if _, ok := pub.(ed25519.PublicKey); !ok {
		return nil, "", time.Time{}, fmt.Errorf("ca: device key must be ed25519, got %T", pub)
	}
	if devID == "" {
		return nil, "", time.Time{}, errors.New("ca: empty dev_id")
	}
	if days <= 0 {
		days = DefaultCertDays
	}
	sn, err := randomSerial()
	if err != nil {
		return nil, "", time.Time{}, err
	}
	notAfter = now.Add(time.Duration(days) * 24 * time.Hour)
	u := &url.URL{Scheme: devURIScheme, Host: "dev", Path: "/" + devID}
	tmpl := &x509.Certificate{
		SerialNumber: sn,
		Subject:      pkix.Name{CommonName: devID},
		URIs:         []*url.URL{u},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, c.cert, pub, c.key)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return certPEM, serialHex(sn), notAfter, nil
}

// Verify confirms cert chains to this CA and is valid at now, returning the
// dev_id and serial it carries. It is the renew-path authenticator: a cert that
// does not verify (wrong issuer, expired) yields an error and no identity. The
// denylist check is layered on top by the caller (it needs the store).
func (c *CA) Verify(cert *x509.Certificate, now time.Time) (devID, serial string, err error) {
	if cert == nil {
		return "", "", errors.New("ca: no client certificate presented")
	}
	opts := x509.VerifyOptions{
		Roots:       c.Pool(),
		CurrentTime: now,
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	if _, err := cert.Verify(opts); err != nil {
		return "", "", fmt.Errorf("ca: client cert does not verify: %w", err)
	}
	devID = DevIDFromCert(cert)
	if devID == "" {
		return "", "", errors.New("ca: cert carries no dev_id")
	}
	return devID, serialHex(cert.SerialNumber), nil
}

// DevIDFromCert reads the dev_id from a leaf cert: the URI SAN
// (tokenomics://dev/<id>) is authoritative, with the CommonName as fallback.
func DevIDFromCert(cert *x509.Certificate) string {
	for _, u := range cert.URIs {
		if u.Scheme == devURIScheme && u.Host == "dev" {
			return strings.TrimPrefix(u.Path, "/")
		}
	}
	return cert.Subject.CommonName
}

// SerialHex returns a cert's serial as lowercase hex (the denylist key form).
func SerialHex(cert *x509.Certificate) string { return serialHex(cert.SerialNumber) }

// SPKISHA256 returns the base64(sha256(SubjectPublicKeyInfo)) pin for a cert —
// the out-of-band value an agent pins with `enroll --pin` (ADR-S30, HPKP-style).
func SPKISHA256(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:])
}

func randomSerial() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
}

func serialHex(sn *big.Int) string {
	b := sn.Bytes()
	if len(b) == 0 {
		return "00"
	}
	return hex.EncodeToString(b)
}
