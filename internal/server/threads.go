package server

import (
	"net/http"

	"tokenomics/internal/store"
)

// threadMsg is one admin/auditor-facing thread row. Body is a POINTER so it can be
// OMITTED entirely for a read-only auditor principal — the chat-body carve-out
// (VAL-AUDIT-003). Metadata (seq/from/kind/at) is always present.
type threadMsg struct {
	Seq  int64  `json:"seq"`
	From string `json:"from"`
	Kind string `json:"kind"`
	At   string `json:"at"`
	Body string `json:"body,omitempty"`
}

// handleThread answers GET /v1/threads/{id} — the admin thread-read surface. It is
// the enforcement point for the AUDITOR PII carve-out on chat bodies (DESIGN §7,
// P18, VAL-AUDIT-003): a read-only Auditor principal receives thread METADATA
// ONLY (from/seq/kind/timestamps) — the messages.body content is filtered out
// server-side — while a full Admin sees the body. This proves the carve-out is a
// server-side decision, not a client-hidden field.
//
// It requires CapReadFleet (which the Auditor holds) and reads the encrypted
// message store, decrypting bodies only for principals that are NOT read-only
// auditors.
func (s *Server) handleThread(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapReadFleet)
	if !ok {
		return
	}
	if s.messages == nil {
		writeError(w, r, http.StatusServiceUnavailable, "message store not configured")
		return
	}
	threadID := r.PathValue("id")
	participants := store.ThreadParticipants(threadID)
	if len(participants) == 0 {
		writeError(w, r, http.StatusNotFound, "unknown thread")
		return
	}

	// Resolve the thread's messages via a participant's authoritative pull, then
	// keep only this thread's rows (a dev may belong to several threads).
	msgs, _, err := s.messages.Since(r.Context(), participants[0], 0, 1000)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "thread read failed")
		return
	}

	auditor := isAuditor(p) // read-only auditor → metadata only, NO chat body
	out := make([]threadMsg, 0, len(msgs))
	for _, m := range msgs {
		if m.ThreadID != threadID {
			continue
		}
		row := threadMsg{
			Seq:  m.Seq,
			From: m.From,
			Kind: m.Kind,
			At:   m.At.UTC().Format("2006-01-02T15:04:05Z07:00"),
		}
		if !auditor {
			row.Body = string(m.Body) // full body for a capability-holding admin
		}
		out = append(out, row)
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"thread_id":     threadID,
		"messages":      out,
		"body_redacted": auditor, // true when the auditor carve-out stripped bodies
	})
}
