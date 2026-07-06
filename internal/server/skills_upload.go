package server

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"

	"tokenomics/internal/store"
)

// MaxSkillBlobBytes caps a single decompressed skill blob at 5MB (RES-6, DESIGN
// §11). The upload path is exempt from the 256KB envelope cap and enforces this
// larger, streamed cap of its own.
const MaxSkillBlobBytes int64 = 5 << 20 // 5 MiB

// handleSkillUpload serves PUT /v1/skills/{sha256} (mTLS): it STREAMS a gzip skill
// blob (exempt from the 256KB envelope cap, own ≤5MB cap), requires the device's
// skills.content consent, AES-GCM-encrypts and refcounts it in the CAS, returns
// 201 on a new blob and 204 when it already exists (CAS dedupe — no re-upload, no
// re-encrypt), and 413 when the blob exceeds 5MB (VAL-REPORT-006).
//
// The URL is content-addressed: the uploaded plaintext MUST hash to the {sha256}
// in the path, else the upload is rejected 400 (integrity — a client cannot store
// a blob under a sha it does not match).
func (s *Server) handleSkillUpload(w http.ResponseWriter, r *http.Request) {
	devID, ok := s.requireAgent(w, r)
	if !ok {
		return
	}
	sha := r.PathValue("sha256")
	if sha == "" {
		writeError(w, r, http.StatusBadRequest, "sha256 path value required")
		return
	}

	// Consent gate: the uploading device must currently grant skills.content.
	consented, err := s.store.HasConsent(r.Context(), devID, store.ScopeSkillsContent)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "consent lookup failed")
		return
	}
	if !consented {
		writeError(w, r, http.StatusForbidden, "skills.content consent required")
		return
	}

	// CAS dedupe: an already-stored blob short-circuits to 204 BEFORE reading the
	// body — zero re-transfer, zero re-encrypt for a sha the server already has.
	if has, err := s.store.HasBlob(r.Context(), sha); err != nil {
		writeError(w, r, http.StatusInternalServerError, "blob lookup failed")
		return
	} else if has {
		// This device now references the (already-stored) blob — record the ref so
		// the CAS refcount counts it and a later skills.content purge GCs correctly
		// (CONSENT-006). Dedupe still short-circuits the transfer/re-encrypt.
		if err := s.store.RefSkillBlob(r.Context(), devID, sha); err != nil {
			writeError(w, r, http.StatusInternalServerError, "blob ref failed")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// Stream + bound the body to the 5MB blob cap (independent of the envelope
	// cap). MaxBytesReader wraps whatever the middleware exempted for this route.
	capped := http.MaxBytesReader(w, r.Body, MaxSkillBlobBytes)
	plain, err := readSkillBlob(r, capped)
	if err != nil {
		// Both the compressed-wire cap (MaxBytesReader) and the decompressed cap
		// (errSkillBlobTooLarge) map to 413 with the same 5MB-cap message.
		if isMaxBytesError(err) || err == errSkillBlobTooLarge {
			writeError(w, r, http.StatusRequestEntityTooLarge, "skill blob exceeds 5MB cap")
			return
		}
		writeError(w, r, http.StatusBadRequest, "unreadable or malformed gzip blob")
		return
	}

	// Content-addressed integrity: the plaintext must match the path sha256.
	sum := sha256.Sum256(plain)
	if hex.EncodeToString(sum[:]) != sha {
		writeError(w, r, http.StatusBadRequest, "content hash does not match {sha256}")
		return
	}

	created, err := s.store.PutSkillBlob(r.Context(), sha, plain)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "blob store failed")
		return
	}
	// Record this device's reference in the CAS refcount ledger (CONSENT-006).
	if err := s.store.RefSkillBlob(r.Context(), devID, sha); err != nil {
		writeError(w, r, http.StatusInternalServerError, "blob ref failed")
		return
	}
	if created {
		w.WriteHeader(http.StatusCreated)
		return
	}
	// Raced with a concurrent upload of the same sha — still a successful dedupe.
	w.WriteHeader(http.StatusNoContent)
}

// errSkillBlobTooLarge marks a gunzip output that overran the decompressed 5MB
// cap — a compression bomb whose tiny wire body slips past MaxBytesReader.
var errSkillBlobTooLarge = &skillBlobError{"decompressed skill blob too large"}

type skillBlobError struct{ msg string }

func (e *skillBlobError) Error() string { return e.msg }

// readSkillBlob reads the (wire-capped) body, gunzipping when Content-Encoding is
// gzip. The raw path is bounded by the caller's MaxBytesReader; the gzip path is
// bounded SEPARATELY here on the DECOMPRESSED bytes (LimitReader to the 5MB cap +1
// to detect overrun) so a compression bomb — a tiny wire stream that inflates past
// the cap — cannot exceed the 5MB decompressed cap. Overrun returns
// errSkillBlobTooLarge, which the handler maps to 413.
func readSkillBlob(r *http.Request, body io.Reader) ([]byte, error) {
	if r.Header.Get("Content-Encoding") != "gzip" {
		return io.ReadAll(body)
	}
	zr, err := gzip.NewReader(body)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	// Read one byte past the cap to detect overrun without buffering unbounded.
	plain, err := io.ReadAll(io.LimitReader(zr, MaxSkillBlobBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(plain)) > MaxSkillBlobBytes {
		return nil, errSkillBlobTooLarge
	}
	return plain, nil
}
