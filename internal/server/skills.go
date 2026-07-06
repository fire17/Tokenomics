package server

import (
	"errors"
	"net/http"

	"tokenomics/internal/store"
)

// skillRosterEntry is one row of the device skill roster: name + content hash +
// harness + last-seen. It carries NO blob content (VAL-SRV-004).
type skillRosterEntry struct {
	Name    string `json:"name"`
	SHA256  string `json:"sha256"`
	Harness string `json:"harness"`
	SeenAt  string `json:"seen_at"`
}

// handleDevSkills answers GET /v1/devs/{id}/skills — the canonical roster route
// (RES-18). It requires the caller's read-fleet capability AND the target
// device's `skills.list` consent; a device without that consent yields an empty
// roster (VAL-SRV-004). It never returns blob content.
func (s *Server) handleDevSkills(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	devID := r.PathValue("id")
	if _, err := s.store.Dev(r.Context(), devID); err != nil {
		writeError(w, r, http.StatusNotFound, "device not found")
		return
	}

	consented, err := s.store.HasConsent(r.Context(), devID, store.ScopeSkillsList)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "consent lookup failed")
		return
	}
	if !consented {
		// No skills.list consent → no roster (empty, not an error).
		writeJSON(w, r, http.StatusOK, map[string]any{"dev_id": devID, "skills": []skillRosterEntry{}})
		return
	}

	refs, err := s.store.DevSkills(r.Context(), devID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "roster lookup failed")
		return
	}
	out := make([]skillRosterEntry, 0, len(refs))
	for _, ref := range refs {
		out = append(out, skillRosterEntry{
			Name: ref.Name, SHA256: ref.SHA256, Harness: ref.Harness,
			SeenAt: ref.SeenAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
		})
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"dev_id": devID, "skills": out})
}

// handleSkillContent answers GET /v1/skills/{sha256} — the canonical full-content
// route (RES-18). It is capability-gated (CapReadSkillContent, which the Auditor
// role lacks — VAL-SRV-006) AND requires that SOME device holding this blob has
// granted `skills.content` consent (VAL-SRV-005). Content is served as text and
// NEVER executed. A non-capable caller gets 403; a non-consented blob gets 403.
func (s *Server) handleSkillContent(w http.ResponseWriter, r *http.Request) {
	// The capability check itself enforces the Auditor carve-out server-side.
	if _, ok := s.require(w, r, CapReadSkillContent); !ok {
		return
	}
	sha := r.PathValue("sha256")

	// Consent gate: at least one device that references this blob must have
	// granted skills.content. This keeps the content read consent-bound even
	// though the URL is content-addressed (VAL-SRV-005).
	consented, err := s.blobHasContentConsent(r, sha)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "consent lookup failed")
		return
	}
	if !consented {
		writeError(w, r, http.StatusForbidden, "skills.content consent required")
		return
	}

	plain, err := s.store.SkillContent(r.Context(), sha)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "skill blob not found")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "blob read failed")
		return
	}
	// Served as text, never executed (VAL-SRV-005). text/plain prevents any
	// content-sniffing to an executable type.
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Content-addressed blob: the bytes for a hash can never change, so the
	// response is cacheable forever (cache-forever-by-hash). `private` because
	// the read is capability- and consent-gated. A warm open costs 0 network.
	etag := `"` + sha + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(plain)
}

// blobHasContentConsent reports whether any device that has this blob in its
// roster currently grants skills.content. This is the server-side consent bind
// for a content-addressed blob URL.
func (s *Server) blobHasContentConsent(r *http.Request, sha string) (bool, error) {
	devs, err := s.store.Devs(r.Context())
	if err != nil {
		return false, err
	}
	for _, d := range devs {
		refs, err := s.store.DevSkills(r.Context(), d.DevID)
		if err != nil {
			continue
		}
		for _, ref := range refs {
			if ref.SHA256 == sha {
				ok, err := s.store.HasConsent(r.Context(), d.DevID, store.ScopeSkillsContent)
				if err != nil {
					return false, err
				}
				if ok {
					return true, nil
				}
			}
		}
	}
	return false, nil
}
