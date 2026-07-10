package server

import (
	"encoding/json"
	"net/http"
	"strconv"

	"tokenomics/internal/audit"
)

// withAudit is the audit middleware (DESIGN §17, P17, VAL-AUDIT-002). It wraps the
// mux so that EVERY successful admin MUTATION (a POST/PUT/DELETE that resolves to
// an authenticated admin principal and returns 2xx) appends one hash-chained audit
// entry capturing actor + role + action + target. It is off the hot READ path
// (GETs are never audited) and the append is a single in-memory hash — well under
// the <5ms budget (DESIGN §11).
//
// Agent-transport routes (inbox/outbox/report/enroll) authenticate via mTLS/agent
// identity, not the admin auth seam, so s.principal is anonymous for them and they
// are NOT audited here (they are not admin mutations). Non-2xx outcomes (a CSRF
// 403, a validation 400) are likewise not recorded — no mutation happened.
func (s *Server) withAudit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isMutatingMethod(r.Method) {
			next.ServeHTTP(w, r)
			return
		}
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if rec.status < 200 || rec.status >= 300 {
			return // no mutation committed → nothing to audit
		}
		if s.store == nil {
			return
		}
		p := s.principal(r)
		if !p.Authenticated || p.Sub == "" {
			return // not an authenticated admin mutation (e.g. an agent-plane call)
		}
		// action = the operation; target = the addressed resource. detail carries
		// the request id for correlation — never a secret or body. It publishes an
		// Audit-only Event so it and every system emitter share one auditFromEvent
		// write path (the bus auditSink).
		s.bus.publish(r.Context(), Event{
			Kind:   r.Method + " " + r.URL.Path,
			Actor:  p.Sub,
			Role:   string(p.Role),
			Target: r.URL.Path,
			Detail: map[string]string{"request_id": RequestID(r.Context())},
			Audit:  true,
		})
	})
}

// isMutatingMethod reports whether m is a state-changing HTTP method that a
// successful admin call should audit.
func isMutatingMethod(m string) bool {
	switch m {
	case http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch:
		return true
	default:
		return false
	}
}

// handleAudit answers GET /v1/audit with the hash-chained, tamper-evident audit
// log (VAL-AUDIT-001/002). It requires CapReadAudit (Auditor holds it). The audit
// rows carry actor/role/action/target/chain-hashes ONLY — never a chat body,
// per-dev PII, or skill content (the auditor carve-out is satisfied by
// construction: no such value is ever written into an audit entry).
//
// With ?verify=1 it runs the chain-verification pass and returns whether the chain
// is intact plus the index of the first break on a tamper — the operator-facing
// tamper-detection surface.
func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadAudit); !ok {
		return
	}
	if s.store == nil {
		writeJSON(w, r, http.StatusOK, map[string]any{"audit": []any{}, "count": 0})
		return
	}
	entries, err := s.store.AuditEntries(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "audit read failed")
		return
	}
	if r.URL.Query().Get("verify") != "" {
		brokenAt, ok, err := s.store.VerifyAuditChain(r.Context())
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "audit verify failed")
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]any{
			"ok":        ok,
			"broken_at": brokenAt,
			"count":     len(entries),
		})
		return
	}
	// Cursor paging (VAL-SPA-028): with ?cursor / ?limit the log is served
	// newest-first in pages; `next_cursor` is the seq to continue from (0 = no
	// more). Without either param the full chain is returned in chain order —
	// the original shape (and what ?verify consumers audit against).
	q := r.URL.Query()
	if q.Get("cursor") != "" || q.Get("limit") != "" {
		limit := 50
		if v := q.Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 200 {
				writeError(w, r, http.StatusBadRequest, "limit must be 1..200")
				return
			}
			limit = n
		}
		// cursor = exclusive upper bound on seq (page walks toward older rows).
		before := int64(0)
		if v := q.Get("cursor"); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				writeError(w, r, http.StatusBadRequest, "cursor must be a seq number")
				return
			}
			before = n
		}
		page := make([]audit.Entry, 0, limit)
		for i := len(entries) - 1; i >= 0 && len(page) < limit; i-- {
			if before > 0 && entries[i].Seq >= before {
				continue
			}
			page = append(page, entries[i])
		}
		next := int64(0)
		if len(page) > 0 && page[len(page)-1].Seq > 1 {
			next = page[len(page)-1].Seq
		}
		writeJSON(w, r, http.StatusOK, map[string]any{
			"audit":       page,
			"count":       len(entries),
			"next_cursor": next,
		})
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"audit": entries, "count": len(entries)})
}

// handleAuditExport answers GET /v1/audit/export with the full audit chain as a
// downloadable NDJSON stream (VAL-AUDIT-EXPORT-001; dossier
// .deify/revamp-A1-server-plane.md:31 verdict G "one audit chain + export").
// One audit.Entry per line, in chain order
// (seq ascending), so the export is byte-verifiable against the hash chain the
// ?verify pass walks. CapReadAudit-gated like the read route; rows carry
// actor/role/action/target/chain-hashes only — never a chat body or PII, so the
// auditor carve-out holds for the export too. Entries stream through a flushed
// encoder rather than one buffered JSON document, so an unbounded chain (the
// documented P10 exception) downloads without a proportional server allocation.
func (s *Server) handleAuditExport(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadAudit); !ok {
		return
	}
	var entries []audit.Entry
	if s.store != nil {
		var err error
		entries, err = s.store.AuditEntries(r.Context())
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "audit read failed")
			return
		}
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", `attachment; filename="audit-export.ndjson"`)
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	fl, _ := w.(http.Flusher)
	for i, e := range entries {
		if err := enc.Encode(e); err != nil {
			return // client went away mid-stream; nothing to unwind
		}
		if fl != nil && (i+1)%exportFlushEvery == 0 {
			fl.Flush()
		}
	}
	if fl != nil {
		fl.Flush()
	}
}

// exportFlushEvery bounds how many NDJSON rows buffer before an explicit flush —
// small enough that a long export streams visibly, large enough to not syscall
// per row.
const exportFlushEvery = 256

// isAuditor reports whether the principal holds the read-only Auditor role — the
// role scoped to aggregate/compliance data only. The auditor privacy invariant
// (DESIGN §7, P18) filters chat bodies, per-dev raw PII (usage rows, hostname),
// and skill content out of every auditor-facing response server-side. Skill
// content is already gated by CapReadSkillContent (which Auditor lacks); the chat
// and PII carve-outs are enforced by this role check in their handlers
// (VAL-AUDIT-003/005).
func isAuditor(p Principal) bool { return p.Role == RoleAuditor }
