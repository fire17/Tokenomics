package server

import (
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"tokenomics/internal/ca"
)

// RateConfig is a token-bucket rate limit: PerMinute tokens refill steadily and
// Burst is the bucket capacity (the number of requests allowed instantaneously).
type RateConfig struct {
	PerMinute int
	Burst     int
}

// Enabled reports whether the limit is active (a zero config disables it).
func (c RateConfig) Enabled() bool { return c.PerMinute > 0 && c.Burst > 0 }

// DefaultAgentRate is the per-certificate agent budget (DESIGN §11): 60 req/min,
// burst 20 (VAL-SEC-017).
var DefaultAgentRate = RateConfig{PerMinute: 60, Burst: 20}

// DefaultEnrollRate is the pre-cert enrollment budget (DESIGN §11): 5/min per
// source IP (VAL-SEC-018).
var DefaultEnrollRate = RateConfig{PerMinute: 5, Burst: 5}

// maxRateKeys bounds the per-key bucket map so a flood of distinct keys (e.g.
// spoofed source IPs) cannot grow it without limit (P10/P16). Oldest-touched keys
// are dropped; a dropped key simply re-earns a full bucket (fail-open, honest).
const maxRateKeys = 8192

// rateLimiter is a keyed token-bucket limiter safe for concurrent use.
type rateLimiter struct {
	cfg   RateConfig
	now   func() time.Time
	mu    sync.Mutex
	seq   uint64
	items map[string]*rateBucket
}

type rateBucket struct {
	tokens   float64
	last     time.Time
	touchSeq uint64
}

func newRateLimiter(cfg RateConfig, now func() time.Time) *rateLimiter {
	if now == nil {
		now = time.Now
	}
	return &rateLimiter{cfg: cfg, now: now, items: make(map[string]*rateBucket)}
}

// allow consumes one token for key, returning ok, the remaining whole tokens in
// the bucket (for the X-RateLimit-Remaining header), and — when denied — the
// duration until the next token becomes available (the Retry-After hint).
func (l *rateLimiter) allow(key string) (ok bool, remaining int, retryAfter time.Duration) {
	if !l.cfg.Enabled() {
		return true, 0, 0
	}
	ratePerSec := float64(l.cfg.PerMinute) / 60.0
	burst := float64(l.cfg.Burst)
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()

	b := l.items[key]
	if b == nil {
		if len(l.items) >= maxRateKeys {
			l.evictOldestLocked()
		}
		b = &rateBucket{tokens: burst, last: now}
		l.items[key] = b
	} else if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
		b.tokens += elapsed * ratePerSec
		if b.tokens > burst {
			b.tokens = burst
		}
		b.last = now
	}
	l.seq++
	b.touchSeq = l.seq

	if b.tokens >= 1 {
		b.tokens--
		return true, int(b.tokens), 0
	}
	// Deny: time until the bucket accrues one whole token.
	need := (1 - b.tokens) / ratePerSec
	ra := time.Duration(need * float64(time.Second))
	if ra < time.Second {
		ra = time.Second // Retry-After is whole seconds; never advertise 0
	}
	return false, 0, ra
}

func (l *rateLimiter) evictOldestLocked() {
	var oldestKey string
	oldest := ^uint64(0)
	for k, b := range l.items {
		if b.touchSeq < oldest {
			oldest, oldestKey = b.touchSeq, k
		}
	}
	if oldestKey != "" {
		delete(l.items, oldestKey)
	}
}

// withRateLimit is the rate-limit middleware (DESIGN §11 chain: after request-id,
// before body-cap). Agent DATA routes are limited per certificate (VAL-SEC-017);
// the pre-cert enroll route is limited per source IP (VAL-SEC-018). Admin routes
// are untouched here (their token bucket rides the SEAM-AUTH admin plane).
func (s *Server) withRateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case s.enrollLimit.cfg.Enabled() && isEnrollRoute(r):
			ok, remaining, ra := s.enrollLimit.allow(sourceIP(r))
			setRateHeaders(w, s.enrollLimit.cfg.Burst, remaining)
			if !ok {
				rejectRateLimited(w, r, ra)
				return
			}
		case s.agentLimit.cfg.Enabled() && isAgentRoute(r):
			ok, remaining, ra := s.agentLimit.allow(agentRateKey(r))
			setRateHeaders(w, s.agentLimit.cfg.Burst, remaining)
			if !ok {
				rejectRateLimited(w, r, ra)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// setRateHeaders advertises the per-key budget so a client can self-throttle
// instead of discovering the limit only via a 429 (A1 gap#8: the limit was
// invisible). Limit is the bucket capacity (Burst); Remaining is the whole
// tokens left after this request. Neither leaks another principal's state.
func setRateHeaders(w http.ResponseWriter, limit, remaining int) {
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
}

func rejectRateLimited(w http.ResponseWriter, r *http.Request, retryAfter time.Duration) {
	secs := int(retryAfter.Seconds())
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeError(w, r, http.StatusTooManyRequests, "rate limit exceeded; retry after "+strconv.Itoa(secs)+"s")
}

// isEnrollRoute matches the pre-cert enrollment route (POST /v1/enroll only, NOT
// /v1/enroll/token which is an admin route).
func isEnrollRoute(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == "/v1/enroll"
}

// isAgentRoute matches the UNARY mTLS dev-agent routes carrying a per-cert
// request budget. The long-lived SSE stream /v1/nudge is deliberately EXCLUDED:
// it is one persistent connection, governed by the per-cert connection soft-cap
// (§11 conn caps), not the request-rate token bucket — rate-limiting it would
// wrongly throttle a device holding a single stream open.
func isAgentRoute(r *http.Request) bool {
	switch r.URL.Path {
	case "/v1/inbox", "/v1/outbox", "/v1/friends", "/v1/report", "/v1/desired", "/v1/trust", "/v1/renew":
		return true
	}
	return len(r.URL.Path) > len("/v1/skills/") && r.URL.Path[:len("/v1/skills/")] == "/v1/skills/"
}

// agentRateKey isolates the token bucket per certificate: the client-cert serial
// (mTLS), else the X-Dev-ID header (dev-auth seam), else the source IP. Per-cert
// keying is what makes one cert's overuse leave a second cert unaffected.
func agentRateKey(r *http.Request) string {
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
		return "serial:" + ca.SerialHex(r.TLS.PeerCertificates[0])
	}
	if id := r.Header.Get("X-Dev-ID"); id != "" {
		return "dev:" + id
	}
	return "ip:" + sourceIP(r)
}

// sourceIP returns the request's source IP (host part of RemoteAddr).
func sourceIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
