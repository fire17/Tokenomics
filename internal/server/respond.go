package server

import (
	"encoding/json"
	"errors"
	"net/http"
)

// errorBody is the uniform JSON error envelope. It carries a stable machine code,
// a human message, and the request id for correlation — and NEVER a secret,
// stack trace, or internal detail (VAL-SRV-002 discipline).
type errorBody struct {
	Error     string `json:"error"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
}

// writeJSON writes v as JSON with the given status. It sets Content-Type before
// WriteHeader so streaming/flush layers see the right header.
func writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

// writeError writes a uniform error envelope. codeFor maps the status to a stable
// machine code so clients branch on `error`, not the human message.
func writeError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorBody{
		Error:     codeFor(status),
		Message:   msg,
		RequestID: RequestID(r.Context()),
	})
}

// codeFor maps an HTTP status to a stable snake_case machine code.
func codeFor(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "bad_request"
	case http.StatusUnauthorized:
		return "unauthenticated"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusMethodNotAllowed:
		return "method_not_allowed"
	case http.StatusConflict:
		return "conflict"
	case http.StatusRequestEntityTooLarge:
		return "payload_too_large"
	case http.StatusInternalServerError:
		return "internal"
	case http.StatusNotImplemented:
		return "not_implemented"
	default:
		return "error"
	}
}

// principal authenticates the request via the configured seam. It returns the
// principal and whether the caller is authenticated. Handlers reject anonymous
// callers with require().
func (s *Server) principal(r *http.Request) Principal {
	p, ok := s.auth.Authenticate(r)
	if !ok {
		return Principal{}
	}
	return p
}

// require authenticates AND authorizes: it returns the principal and true when
// the caller is authenticated and holds cap; otherwise it writes 401 (anonymous)
// or 403 (authenticated but lacking the capability) and returns false.
func (s *Server) require(w http.ResponseWriter, r *http.Request, cap Capability) (Principal, bool) {
	p := s.principal(r)
	if !p.Authenticated {
		writeError(w, r, http.StatusUnauthorized, "authentication required")
		return Principal{}, false
	}
	if !p.Can(cap) {
		writeError(w, r, http.StatusForbidden, "insufficient capability")
		return p, false
	}
	// Audit every authorized PRIVILEGED (state-changing) action, always recording
	// the acting principal's role (VAL-RBAC-001 evidence: "audit records role on
	// each privileged action"). Reads are not audited here to keep the log signal
	// on mutations; break-glass/login/freeze add their own richer records.
	if isWriteMethod(r.Method) {
		s.audit(r, p.Sub, p.Role, r.Method+" "+r.URL.Path, "", "cap="+string(cap))
	}
	return p, true
}

// isWriteMethod reports whether m is a state-changing HTTP method.
func isWriteMethod(m string) bool {
	switch m {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

// isMaxBytesError reports whether err is the body-cap overflow from
// http.MaxBytesReader, so a handler that reads an oversized body maps it to 413.
func isMaxBytesError(err error) bool {
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}
