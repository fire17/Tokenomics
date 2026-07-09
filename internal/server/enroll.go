package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"net/http"
	"strings"
	"time"

	"tokenomics/internal/ca"
	"tokenomics/internal/enroll"
	"tokenomics/internal/store"
)

// maxEnrollTokenTTL is the enrollment-token expiry ceiling (ADR-S21: ≤24h). A
// mint request may ask for less; anything more is clamped down to this.
const maxEnrollTokenTTL = 24 * time.Hour

// handleEnroll implements POST /v1/enroll (VAL-ENROLL-001/002/005). It verifies a
// single-use, unexpired token by HASH, burns it, generates an opaque
// server-authoritative dev_id, issues a 30d mTLS cert on the device's CSR key,
// records the serial (feeds the denylist), and returns the cert + CA + dev_id +
// server SPKI + ROOT verify keys + the anti-replay version_floor. The token is
// authenticated here, so this route is deliberately NOT behind the admin auth seam.
func (s *Server) handleEnroll(w http.ResponseWriter, r *http.Request) {
	if s.ca == nil {
		writeError(w, r, http.StatusServiceUnavailable, "device CA not configured")
		return
	}
	var req enroll.Request
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid enroll request: "+err.Error())
		return
	}
	if strings.TrimSpace(req.Token) == "" || strings.TrimSpace(req.CSR) == "" {
		writeError(w, r, http.StatusBadRequest, "token and csr are required")
		return
	}
	pub, err := parseCSRPublicKey(req.CSR)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid csr: "+err.Error())
		return
	}

	now := s.now()
	// Burn the token FIRST (single-use, hashed compare). A wrong/expired/used/
	// revoked token is uniformly rejected so nothing is issued.
	if _, err := s.store.ConsumeEnrollToken(r.Context(), hashToken(req.Token), now); err != nil {
		s.writeTokenError(w, r, err)
		return
	}

	// Server-authoritative opaque dev_id — the client's name/dev_id are ignored.
	devID, err := store.NewDevID()
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "identity generation failed")
		return
	}
	certPEM, serial, notAfter, err := s.ca.Issue(pub, devID, s.certDays, now)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "certificate issuance failed")
		return
	}
	if _, err := s.store.CreateDev(r.Context(), store.Dev{DevID: devID, Name: req.Name, Status: "active", EnrolledAt: now, LastSeen: now}); err != nil {
		writeError(w, r, http.StatusInternalServerError, "device registration failed")
		return
	}
	// Enrollment grants ONLY the enroll-implied inventory scope; every opt-in scope
	// (economics/usage/skills.list/skills.content) defaults OFF, so a freshly
	// enrolled device is managed-for-config-only and reports nothing beyond
	// inventory until the dev explicitly grants more (CONSENT-003, P18).
	if err := s.store.GrantConsent(r.Context(), devID, store.ScopeInventory); err != nil {
		writeError(w, r, http.StatusInternalServerError, "consent init failed")
		return
	}
	if err := s.store.PutCert(r.Context(), store.DeviceCert{Serial: serial, DevID: devID, NotAfter: notAfter, IssuedAt: now}); err != nil {
		writeError(w, r, http.StatusInternalServerError, "cert record failed")
		return
	}
	floor, _ := s.store.DesiredVersion(r.Context(), devID)

	writeJSON(w, r, http.StatusOK, enroll.Response{
		Cert:         string(certPEM),
		CA:           string(s.ca.CertPEM()),
		DevID:        devID,
		ServerSPKI:   s.serverSPKI,
		RootPub:      s.rootPubBytes(),
		VersionFloor: floor,
	})
}

// handleRenew implements POST /v1/renew (VAL-ENROLL-004/005). It authenticates
// the caller by its CURRENT mTLS cert (no admin token), refuses a denylisted
// serial, and issues a fresh 30d cert on the SAME dev_id, returning the current
// version_floor. A missing/unverifiable client cert is a 401.
func (s *Server) handleRenew(w http.ResponseWriter, r *http.Request) {
	if s.ca == nil {
		writeError(w, r, http.StatusServiceUnavailable, "device CA not configured")
		return
	}
	peer := peerCert(r)
	if peer == nil {
		writeError(w, r, http.StatusUnauthorized, "renew requires the current device mTLS certificate")
		return
	}
	now := s.now()
	devID, serial, err := s.ca.Verify(peer, now)
	if err != nil {
		writeError(w, r, http.StatusUnauthorized, "client certificate not valid for renew")
		return
	}
	// Denylisted serials cannot self-renew (ADR-S7).
	if deny, _ := s.store.IsCertDenylisted(r.Context(), serial); deny {
		writeError(w, r, http.StatusForbidden, "certificate is revoked")
		return
	}

	var req enroll.RenewRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid renew request: "+err.Error())
		return
	}
	pub, err := parseCSRPublicKey(req.CSR)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid csr: "+err.Error())
		return
	}
	certPEM, newSerial, notAfter, err := s.ca.Issue(pub, devID, s.certDays, now)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "certificate issuance failed")
		return
	}
	if err := s.store.PutCert(r.Context(), store.DeviceCert{Serial: newSerial, DevID: devID, NotAfter: notAfter, IssuedAt: now}); err != nil {
		writeError(w, r, http.StatusInternalServerError, "cert record failed")
		return
	}
	floor, _ := s.store.DesiredVersion(r.Context(), devID)

	writeJSON(w, r, http.StatusOK, enroll.RenewResponse{
		Cert:         string(certPEM),
		CA:           string(s.ca.CertPEM()),
		DevID:        devID, // UNCHANGED — same identity across renew (RES-15)
		VersionFloor: floor,
	})
}

// ---- Admin enrollment-token slice (VAL-ENROLL-006) -------------------------

// mintTokenRequest is the POST /v1/enroll/token body. TTL is optional and clamped
// to ≤24h; Name is a friendly label.
type mintTokenRequest struct {
	Name string `json:"name"`
	TTL  string `json:"ttl,omitempty"` // Go duration string, e.g. "1h"; clamped ≤24h
}

// mintTokenResponse returns the plaintext token EXACTLY ONCE (it is never stored
// or listable afterward). The caller records it out-of-band for the device.
// InstallCmd is the ready-to-paste device enrollment command (VAL-FLEET-015);
// it embeds the same display-once plaintext, so the same never-persist rule
// applies to it client-side (VAL-FLEET-016).
type mintTokenResponse struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Token      string    `json:"token"`
	ExpiresAt  time.Time `json:"expires_at"`
	InstallCmd string    `json:"install_cmd"`
}

// tokenListItem is a listed token — never a plaintext value (VAL-ENROLL-006).
type tokenListItem struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	ExpiresAt time.Time  `json:"expires_at"`
	Used      bool       `json:"used"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	Revoked   bool       `json:"revoked"`
}

// handleMintEnrollToken mints a single-use ≤24h token (capability-gated). It
// returns the plaintext exactly once; only the hash is persisted.
func (s *Server) handleMintEnrollToken(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapManageAdmins)
	if !ok {
		return
	}
	var req mintTokenRequest
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid mint request: "+err.Error())
			return
		}
	}
	ttl := maxEnrollTokenTTL
	if req.TTL != "" {
		d, err := time.ParseDuration(req.TTL)
		if err != nil || d <= 0 {
			writeError(w, r, http.StatusBadRequest, "invalid ttl")
			return
		}
		if d < ttl {
			ttl = d
		}
	}
	plaintext, err := newEnrollTokenSecret()
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "token generation failed")
		return
	}
	expires := s.now().Add(ttl)
	tok, err := s.store.CreateEnrollToken(r.Context(), req.Name, hashToken(plaintext), expires, p.Sub)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "token mint failed")
		return
	}
	// The install command mirrors `tokenomics agent enroll`'s required flags:
	// server URL from the request host, the display-once token, and the server's
	// own SPKI pin (normally supplied out-of-band; echoing it here is safe — it
	// is the server's public key hash, not a secret).
	installCmd := "tokenomics agent enroll --server https://" + r.Host +
		" --token " + plaintext
	if s.serverSPKI != "" {
		installCmd += " --pin " + s.serverSPKI
	}
	writeJSON(w, r, http.StatusCreated, mintTokenResponse{
		ID: tok.ID, Name: tok.Name, Token: plaintext, ExpiresAt: tok.ExpiresAt,
		InstallCmd: installCmd,
	})
}

// handleListEnrollTokens lists outstanding tokens (capability-gated), never
// returning a plaintext value.
func (s *Server) handleListEnrollTokens(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapManageAdmins); !ok {
		return
	}
	toks, err := s.store.EnrollTokens(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list failed")
		return
	}
	out := make([]tokenListItem, 0, len(toks))
	for _, t := range toks {
		out = append(out, tokenListItem{
			ID: t.ID, Name: t.Name, ExpiresAt: t.ExpiresAt,
			Used: t.Used(), UsedAt: t.UsedAt, Revoked: t.Revoked,
		})
	}
	off, lim := pageParams(r)
	page, next := pageSlice(out, off, lim)
	writeJSON(w, r, http.StatusOK, map[string]any{"tokens": page, "next_cursor": next})
}

// pendingTokenItem is one row of the pending-enrollment list (VAL-FLEET-017): a
// still-usable token's metadata, NEVER a plaintext value (VAL-ENROLL-002). Note
// mirrors the friendly label the mint set; created_by is the OIDC sub of the
// admin who minted it.
type pendingTokenItem struct {
	ID        string    `json:"id"`
	Note      string    `json:"note"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// handlePendingEnrollTokens answers GET /v1/enroll/pending — the UNUSED,
// unrevoked, unexpired tokens the onboarding surface lists (VAL-FLEET-017). A
// used/revoked/expired token is not "pending" and is filtered out. It is
// capability-gated (CapManageAdmins) and never returns a plaintext value; the
// admin revokes any of these via DELETE /v1/enroll/token/{id} (VAL-FLEET-018).
func (s *Server) handlePendingEnrollTokens(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapManageAdmins); !ok {
		return
	}
	toks, err := s.store.EnrollTokens(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list failed")
		return
	}
	now := s.now()
	out := make([]pendingTokenItem, 0, len(toks))
	for _, t := range toks {
		// Pending == still enrollable: not burned, not revoked, not past expiry.
		if t.Used() || t.Revoked || now.After(t.ExpiresAt) {
			continue
		}
		out = append(out, pendingTokenItem{
			ID: t.ID, Note: t.Name, CreatedBy: t.CreatedBy,
			CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt,
		})
	}
	off, lim := pageParams(r)
	page, next := pageSlice(out, off, lim)
	writeJSON(w, r, http.StatusOK, map[string]any{"pending": page, "next_cursor": next})
}

// handleRevokeEnrollToken revokes an unused token by id (capability-gated) so it
// can no longer enroll.
func (s *Server) handleRevokeEnrollToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapManageAdmins); !ok {
		return
	}
	id := r.PathValue("id")
	if err := s.store.RevokeEnrollToken(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "token not found")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "revoke failed")
		return
	}
	writeJSON(w, r, http.StatusNoContent, nil)
}

// ---- helpers ---------------------------------------------------------------

// writeTokenError maps a token-consume error to a uniform 4xx that does not
// distinguish the failure mode (a caller cannot probe token state).
func (s *Server) writeTokenError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrTokenUsed),
		errors.Is(err, store.ErrTokenExpired), errors.Is(err, store.ErrTokenRevoked):
		writeError(w, r, http.StatusUnauthorized, "enrollment token invalid, expired, or already used")
	default:
		writeError(w, r, http.StatusInternalServerError, "enrollment failed")
	}
}

// rootPubBytes converts the configured ROOT verify keys to raw byte slices for
// the enroll response ([]byte marshals as base64).
func (s *Server) rootPubBytes() [][]byte {
	if len(s.rootPub) == 0 {
		return nil
	}
	out := make([][]byte, 0, len(s.rootPub))
	for _, k := range s.rootPub {
		out = append(out, []byte(k))
	}
	return out
}

// parseCSRPublicKey parses a PEM CSR, checks its self-signature, and returns the
// device public key it carries.
func parseCSRPublicKey(csrPEM string) (any, error) {
	block, _ := pem.Decode([]byte(csrPEM))
	if block == nil {
		return nil, errors.New("not a PEM certificate request")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, err
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, errors.New("csr signature invalid")
	}
	return csr.PublicKey, nil
}

// peerCert returns the verified/presented client leaf cert, or nil if none.
func peerCert(r *http.Request) *x509.Certificate {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return nil
	}
	return r.TLS.PeerCertificates[0]
}

// hashToken returns the hex sha256 of a plaintext token — the only form stored or
// compared (VAL-ENROLL-002: never a plaintext value).
func hashToken(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

// newEnrollTokenSecret returns a fresh 256-bit URL-safe token plaintext.
func newEnrollTokenSecret() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// spkiFromCertPEM computes the base64(sha256(SPKI)) pin from a leaf cert PEM (used
// by the binary to publish its own server SPKI).
//
//nolint:unused // reserved: SPKI-pin publication helper for the enroll/pin ceremony (ADR-S30), not yet wired.
func spkiFromCertPEM(certPEM []byte) (string, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return "", errors.New("not a PEM certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", err
	}
	return ca.SPKISHA256(cert), nil
}
