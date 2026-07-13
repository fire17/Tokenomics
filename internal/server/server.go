package server

import (
	"context"
	"crypto/ed25519"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"tokenomics/internal/ca"
	"tokenomics/internal/oidc"
	"tokenomics/internal/sign"
	"tokenomics/internal/store"
)

// DefaultMaxBodyBytes is the report/envelope body ceiling (256KB, RES-6). A
// request body over this cap is rejected with 413. The skill-blob upload path
// (≤5MB, a non-goal here) would raise this per-route.
const DefaultMaxBodyBytes int64 = 256 * 1024

// Config parameterizes a Server. Zero values pick safe defaults.
type Config struct {
	Store        store.Store
	Auth         Authenticator      // nil → AnonAuth (every admin route 401)
	Messages     store.MessageStore // nil → agent transport routes return 503
	AgentID      AgentIdentifier    // nil → MTLSAgentID (dev id from mTLS peer cert CN)
	Logger       *slog.Logger       // nil → slog.Default()
	MaxBodyBytes int64              // ≤0 → DefaultMaxBodyBytes
	// Ready reports readiness for GET /v1/healthz. nil → always ready. It must
	// leak nothing (VAL-SRV-002); it returns only a boolean.
	Ready func(ctx context.Context) bool

	// CA issues/renews device mTLS certs (RES-15). nil → the enroll/renew routes
	// return 503 (the control plane is running without a device CA configured).
	CA *ca.CA
	// ServerSPKI is the server's own leaf SPKI pin (base64 sha256), echoed in the
	// enroll response so the agent can record what it pinned out-of-band (ADR-S30).
	ServerSPKI string
	// RootPub is the ROOT ed25519 verify key-set handed to the agent at enroll so
	// it can verify release/trust signatures (ADR-S29). Optional.
	RootPub []ed25519.PublicKey
	// Signer is the ONLINE SUB-KEY signer used to (re-)sign a per-dev DesiredState
	// when a rollback re-assigns a prior immutable rev (VAL-SIGN-004). nil → a
	// NoopSigner: rollback fails closed rather than emit an unsigned unit. The ROOT
	// key NEVER lives here (the air-gapped tokenomicsd sign ceremony holds it,
	// VAL-SIGN-003) — this is the short-lived sub-key only.
	Signer sign.Signer
	// CertDays overrides the issued leaf lifetime (0 → ca.DefaultCertDays = 30).
	CertDays int
	// RateLimit is the per-certificate agent token bucket (VAL-SEC-017). Zero value
	// disables agent rate limiting.
	RateLimit RateConfig
	// EnrollLimit is the per-source-IP pre-cert enroll bucket (VAL-SEC-018). Zero
	// value disables enroll rate limiting.
	EnrollLimit RateConfig
	// Now is the clock seam (0 → time.Now); tests pin it for stable transcripts.
	Now func() time.Time

	// ---- RBAC / SSO (this track) -------------------------------------------

	// Admins is the org-principal + audit + break-glass store (VAL-RBAC-002/006/007).
	// When set (and Auth is nil), the server authenticates admins via OIDC cookie
	// sessions and looks each principal's Role up here on every request — so a
	// client can never assert its own role (§7). nil → the legacy Auth seam only.
	Admins AdminStore
	// OIDC is the SSO Auth-Code+PKCE provider (SEAM-OIDC). nil → the /v1/auth/login
	// flow returns 503 (SSO not configured); an already-set Auth still gates routes.
	OIDC oidc.Provider
	// FreezeSigner signs the emergency freeze blob on four-eyes issuance
	// (VAL-RBAC-004). nil → an unsigned blob is still issued and broadcast, but the
	// Sig field is empty (the online sub-key is the SEAM-KMS injection point).
	FreezeSigner ed25519.PrivateKey
	// Alerter is paged on a break-glass use (VAL-RBAC-006). nil → the alert is only
	// logged at WARN. It must never receive a secret value.
	Alerter func(AuditRecord)
	// LoginRedirect is where a completed OIDC login redirects the browser
	// ("" → "/"). Tests set it to observe the callback without following to the SPA.
	LoginRedirect string
}

// Server is the /v1 HTTP application. It is safe for concurrent use.
type Server struct {
	store    store.Store
	auth     Authenticator
	messages store.MessageStore
	agentID  AgentIdentifier
	log      *slog.Logger
	maxBody  int64
	ready    func(ctx context.Context) bool

	hub     *eventHub
	nudge   *nudgeHub
	bus     *eventBus
	handler http.Handler
	started time.Time

	ca         *ca.CA
	serverSPKI string
	rootPub    []ed25519.PublicKey
	signer     sign.Signer
	certDays   int
	now        func() time.Time

	agentLimit  *rateLimiter
	enrollLimit *rateLimiter
	adminLimit  *rateLimiter
	drops       *dropLedger // plausible-seq ledger for block-dropped sends (VAL-FRIEND-011/012)

	// RBAC / SSO (this track).
	admins        AdminStore
	oidc          oidc.Provider
	sessions      *sessionTable
	pending       *pendingAuthTable
	freezeSigner  ed25519.PrivateKey
	alerter       func(AuditRecord)
	loginRedirect string

	stopSSE  chan struct{}
	stopOnce sync.Once

	// Active freeze window (set by issueFreeze) — the cold-load fleet summary's
	// kill-switch KPI reads it (VAL-FLEET-009).
	freezeMu    sync.Mutex
	freezeUntil time.Time

	// Staged-rollout engine state (revamp B3): live ring/wave progressions keyed
	// by rollout id, guarded by rolloutMu. rolloutOrder preserves creation order
	// for stable listings. The progression is driven off the deploy scheduler tick
	// (evaluateRollouts) and recorded to durable history as DeployRecord rows.
	rolloutMu    sync.Mutex
	rolloutsByID map[string]*RolloutStatus
	rolloutOrder []string
}

// New builds a Server from cfg and wires the middleware chain and routes.
func New(cfg Config) *Server {
	s := &Server{
		store:      cfg.Store,
		auth:       cfg.Auth,
		messages:   cfg.Messages,
		agentID:    cfg.AgentID,
		log:        cfg.Logger,
		maxBody:    cfg.MaxBodyBytes,
		ready:      cfg.Ready,
		hub:        newEventHub(),
		nudge:      newNudgeHub(),
		bus:        newEventBus(),
		started:    time.Now(),
		ca:         cfg.CA,
		serverSPKI: cfg.ServerSPKI,
		rootPub:    cfg.RootPub,
		signer:     cfg.Signer,
		certDays:   cfg.CertDays,
		now:        cfg.Now,

		admins:        cfg.Admins,
		oidc:          cfg.OIDC,
		sessions:      newSessionTable(),
		pending:       newPendingAuthTable(),
		freezeSigner:  cfg.FreezeSigner,
		alerter:       cfg.Alerter,
		loginRedirect: cfg.LoginRedirect,

		stopSSE:      make(chan struct{}),
		rolloutsByID: map[string]*RolloutStatus{},
	}
	if s.loginRedirect == "" {
		s.loginRedirect = "/"
	}
	// Auth resolution: an explicit Auth seam wins (dev header auth, tests). Else,
	// when an AdminStore is configured, admins authenticate via OIDC cookie
	// sessions (the real SSO path). Else nobody is authenticated (401 everywhere).
	if s.auth == nil && s.admins != nil {
		s.auth = AuthFunc(s.sessionAuthenticate)
	}
	if s.auth == nil {
		s.auth = AnonAuth
	}
	if s.agentID == nil {
		s.agentID = MTLSAgentID
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	if s.maxBody <= 0 {
		s.maxBody = DefaultMaxBodyBytes
	}
	if s.ready == nil {
		// Genuine readiness: the store must answer a cheap, side-effect-free read.
		// A reachable store (even with zero pending approvals) is ready; a transport
		// error means "up but not serving" (VAL-SRV-002: boolean only, leaks nothing).
		// ponytail: store-reachability only; add a messages-DB ping if that backend
		// later develops an independent liveness failure mode.
		s.ready = func(ctx context.Context) bool {
			_, err := s.store.PendingApprovals(ctx)
			return err == nil
		}
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.signer == nil {
		s.signer = sign.NoopSigner{} // fail-closed: rollback refuses rather than emit unsigned
	}
	s.agentLimit = newRateLimiter(cfg.RateLimit, s.now)
	s.enrollLimit = newRateLimiter(cfg.EnrollLimit, s.now)
	// Admin plane is always metered at a generous fixed budget (VAL-RATELIMIT-001).
	// ponytail: no config knob until an operator actually needs to tune/disable it.
	s.adminLimit = newRateLimiter(DefaultAdminRate, s.now)
	s.drops = newDropLedger()
	// One publish → four subscribers: admin SSE, agent nudge, durable audit, and
	// the per-admin notification sink (mission-003, VAL-NOTIF-006 — a W-FOUND
	// no-op stub until W-NOTIF fills it in notifications.go).
	s.bus.subscribe(s.fleetSink)
	s.bus.subscribe(s.nudgeSink)
	s.bus.subscribe(s.auditSink)
	s.bus.subscribe(s.notifSink)
	s.handler = s.buildChain(s.routes())
	return s
}

// Handler returns the composed http.Handler (middleware chain + /v1 mux). The
// TLS binary serves this; tests drive it via httptest.
func (s *Server) Handler() http.Handler { return s.handler }

// Drain signals long-lived SSE handlers to close so a graceful shutdown can
// complete promptly (in-flight unary requests still finish via the http.Server's
// own drain). It is idempotent and safe to register as http.Server.OnShutdown.
func (s *Server) Drain() {
	s.stopOnce.Do(func() { close(s.stopSSE) })
}

// ServeHTTP lets Server satisfy http.Handler directly.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

// buildChain wraps the mux with the middleware, outermost first: recover →
// request-id → logging → body-cap → mux. Recovery is outermost so a panic in any
// layer still yields a clean 500 and a logged event with no orphaned state.
func (s *Server) buildChain(mux http.Handler) http.Handler {
	// Audit is innermost (wraps the mux) so it observes the routed request + final
	// status: every successful admin mutation appends one hash-chained audit entry
	// off the hot read path (VAL-AUDIT-002).
	h := s.withAudit(mux)
	h = s.withBodyCap(h)
	h = s.withRateLimit(h) // §11: rate-limit ahead of body-cap so a flood is shed cheaply
	h = s.withLogging(h)
	h = s.withRequestID(h)
	h = s.withRecover(h)
	return h
}
