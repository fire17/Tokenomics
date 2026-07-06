package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ctxKey is the private context key type for request-scoped values.
type ctxKey int

const (
	ctxRequestID ctxKey = iota
)

// requestIDHeader is the response/propagation header for the per-request id.
const requestIDHeader = "X-Request-ID"

// statusRecorder captures the status code and byte count for the logging layer
// without buffering the body. It transparently forwards Flush so SSE streams
// still work (VAL-SRV-003).
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
	wrote  bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if !r.wrote {
		r.status = code
		r.wrote = true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if !r.wrote {
		r.status = http.StatusOK
		r.wrote = true
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

// Flush forwards to the underlying writer when it supports flushing (SSE).
func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// withRecover turns a panic in any downstream layer into a clean 500 with a
// logged event — no orphaned goroutine/connection leak (P6/P24, VAL-SRV-001).
func (s *Server) withRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The recover closure already threads the request context (r.Context())
		// into every callee; contextcheck can't see that through the defer.
		defer func() { //nolint:contextcheck // r.Context() is propagated to log + writeError
			if rec := recover(); rec != nil {
				s.log.ErrorContext(r.Context(), "panic recovered",
					"panic", rec, "method", r.Method, "path", r.URL.Path,
					"request_id", RequestID(r.Context()))
				// Best-effort clean error; if headers already sent this is a no-op.
				writeError(w, r, http.StatusInternalServerError, "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// withRequestID assigns a random request id (or honors an inbound one), stashes
// it in the context, and echoes it in the response header for correlation.
func (s *Server) withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(requestIDHeader)
		if id == "" {
			id = newRequestID()
		}
		w.Header().Set(requestIDHeader, id)
		ctx := context.WithValue(r.Context(), ctxRequestID, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// withLogging emits one structured access log line per request. It records
// method, path, status, byte count, and duration — and NEVER the request body,
// auth headers, or any secret value (VAL-SRV-002 discipline).
func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.log.InfoContext(
			r.Context(), "request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"bytes", rec.bytes,
			"duration_ms", time.Since(start).Milliseconds(),
			"request_id", RequestID(r.Context()),
		)
	})
}

// withBodyCap enforces the body-size ceiling. For methods that carry a body it
// (1) fast-rejects a declared Content-Length over the cap with 413, and (2)
// wraps the body in a MaxBytesReader so a chunked/lying client is still capped
// when a handler reads. GET/HEAD/DELETE without a body are untouched
// (assignment evidence: 256KB report ceiling → 413).
//
// The streamed skill-blob upload (PUT /v1/skills/{sha256}) is EXEMPT: it carries a
// blob far larger than the 256KB envelope and applies its own ≤5MB streamed cap
// in-handler (VAL-REPORT-006). Exempting it here keeps the envelope cap tight for
// every other route while letting the CAS upload stream.
func (s *Server) withBodyCap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isSkillUpload(r) {
			next.ServeHTTP(w, r) // handler applies the ≤5MB blob cap itself
			return
		}
		if r.ContentLength > s.maxBody {
			writeError(w, r, http.StatusRequestEntityTooLarge, "request body exceeds "+strconv.FormatInt(s.maxBody, 10)+" byte limit")
			return
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, s.maxBody)
		}
		next.ServeHTTP(w, r)
	})
}

// isSkillUpload reports whether r is the streamed skill-blob upload route, which
// is exempt from the envelope body cap (it applies its own ≤5MB cap in-handler).
func isSkillUpload(r *http.Request) bool {
	return r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/v1/skills/")
}

// newRequestID returns a 128-bit hex request id.
func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// Extremely unlikely; fall back to a time-derived id.
		return "req-" + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}

// RequestID returns the request id stashed in ctx, or "".
func RequestID(ctx context.Context) string {
	if v, ok := ctx.Value(ctxRequestID).(string); ok {
		return v
	}
	return ""
}
