package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"embed"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"tokenomics/internal/atrest"
	"tokenomics/internal/ca"
	"tokenomics/internal/keystore"
	"tokenomics/internal/oidc"
	"tokenomics/internal/server"
	"tokenomics/internal/sign"
	"tokenomics/internal/store"
)

//go:embed spa
var spaFS embed.FS

//go:embed spa2
var spa2FS embed.FS

func main() {
	os.Exit(run())
}

// storeFlushInterval is how often the fleet-store background flusher writes a
// snapshot when --store-db is set. It debounces bursts of mutations into at most
// one disk write per tick; a byte-identical snapshot is skipped entirely.
const storeFlushInterval = 5 * time.Second

// run holds the whole server lifecycle so deferred cleanup (messages.Close,
// signal stop, context cancel) always runs before the process exits; main() only
// maps the returned code into os.Exit (gocritic exitAfterDefer).
func run() int {
	// The air-gapped ROOT signing ceremony is a SEPARATE offline entry point: it
	// never starts the server (VAL-SIGN-003). Dispatch it before any listener/flag
	// setup so the ROOT key path stays wholly outside the running control plane.
	if len(os.Args) > 1 && os.Args[1] == "sign" {
		return runSignCeremony(os.Args[2:], os.Stdout, os.Stderr)
	}

	addr := flag.String("addr", "127.0.0.1:8443", "listen address")
	certFile := flag.String("tls-cert", "", "TLS certificate PEM (empty → ephemeral self-signed)")
	keyFile := flag.String("tls-key", "", "TLS private key PEM (empty → ephemeral self-signed)")
	devAuth := flag.Bool("dev-auth", false, "enable the X-Dev-* header auth seam (SEAM-AUTH; NOT for production)")
	seedDevs := flag.Int("seed-devs", 0, "grow the seeded fleet to N devices (RSS/scale checks)")
	messagesDB := flag.String("messages-db", "", "path to the SQLite messages store (empty → a temp file); Body is AES-GCM at rest")
	certDays := flag.Int("cert-days", ca.DefaultCertDays, "issued device cert lifetime in days (cert_days policy field, ADR-S7; high-security fleets pin 14)")
	seedToken := flag.String("seed-enroll-token", "", "seed a single bootstrap enrollment token at startup (first-device/air-gapped bootstrap before an admin exists)")
	drainTimeout := flag.Duration("drain-timeout", 15*time.Second, "graceful shutdown deadline")
	adminDB := flag.String("admin-db", "", "path to the admin/audit store (empty → a temp JSON file); persists admins + break-glass for the CLI bootstrap. A .db/.sqlite path selects the durable SQLite SEAM-STORE backend (admins, audit log AND break-glass survive restarts)")
	storeDB := flag.String("store-db", "", "path to the fleet-store snapshot (SEAM-STORE); empty ⇒ in-memory only (state lost on restart). Set a stable path to persist devices/consents/reports/approvals/assignments/deploys across restarts (atomic snapshot, debounced); a .db/.sqlite path stores the snapshot in SQLite (may share the --admin-db file)")
	bootstrapOwner := flag.String("bootstrap-owner", "", "create the single first owner (sub|email) then EXIT; refuses if any admin already exists (VAL-RBAC-007)")
	breakGlass := flag.String("break-glass", "", "install a single-use argon2id break-glass credential (dev: the plaintext is hashed at startup, VAL-RBAC-006)")
	devSSO := flag.Bool("dev-sso", false, "mount an in-process OIDC IdP so the Auth-Code+PKCE login runs without an external IdP (SEAM-OIDC stand-in; NOT for production)")
	devEventsFlag := flag.Bool("dev-events", false, "mount POST /dev-events/emit to publish synthetic fleet events (SPA test seam; NOT for production)")
	seedEmpty := flag.Bool("seed-empty", false, "start with ZERO enrolled devices (clears the seeded fleet; onboarding empty-state evidence seam, NOT for production)")
	seedPreviewSpend := flag.Bool("seed-preview-spend", false, "attach consented per-dev usage to the fleet so the config-editor preview renders a spend-weighted delta (SPA evidence seam; NOT for production)")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	// ---- Dev auth seam guard (VAL-SEC — dev-seam) --------------------------
	// --dev-auth (trusts X-Dev-* request headers) and --dev-sso (mounts an
	// in-process IdP) both bypass real admin authentication: anyone who can reach
	// the port gets full control-plane privilege. On a non-loopback bind that is a
	// silent, remotely-reachable privilege escalation, so it is refused outright;
	// even on loopback it is announced with a loud startup banner. devSeam also
	// gates the ephemeral at-rest-key fallback below (fail-closed in production).
	devSeam := *devAuth || *devSSO
	if devSeam {
		loopback, err := isLoopbackAddr(*addr)
		if err != nil {
			logger.Error("parse listen address", "addr", *addr, "err", err)
			return 1
		}
		if !loopback {
			logger.Error("REFUSING TO START: a dev auth seam (--dev-auth/--dev-sso) is enabled on a "+
				"non-loopback listen address — it trusts unauthenticated request headers and is full "+
				"privilege escalation on any reachable interface; bind 127.0.0.1 or drop the dev flags",
				"addr", *addr, "dev_auth", *devAuth, "dev_sso", *devSSO)
			return 1
		}
		fmt.Fprint(os.Stderr, devSeamBanner(*devAuth, *devSSO, *addr))
	}

	// ---- Admin identity + audit + break-glass store (this track) -----------
	// File-backed so the CLI bootstrap and a running server share admins across
	// process invocations (the single-shot bootstrap window, VAL-RBAC-007). A
	// .db/.sqlite path picks the durable SQLite SEAM-STORE backend in
	// internal/store (VAL-SEAM-STORE-001) — admins, the audit log AND the
	// break-glass single-use state all survive a server restart there.
	adminPath := *adminDB
	if adminPath == "" {
		adminPath = filepath.Join(os.TempDir(), "tokenomicsd-admin.json")
	}
	var adminStore server.AdminStore
	var err error
	if store.IsSQLitePath(adminPath) {
		adminStore, err = store.NewSQLAdminStore(adminPath)
	} else {
		adminStore, err = server.NewFileAdminStore(adminPath)
	}
	if err != nil {
		logger.Error("open admin store", "err", err)
		return 1
	}

	// ---- CLI: single-shot first-owner bootstrap (VAL-RBAC-007) -------------
	if *bootstrapOwner != "" {
		a, err := adminStore.BootstrapOwner(context.Background(), *bootstrapOwner, *bootstrapOwner)
		if err != nil {
			_, _ = adminStore.AppendAudit(context.Background(), server.AuditRecord{
				Action: "bootstrap.owner.refused", Sub: *bootstrapOwner, Role: server.RoleOwner,
				Detail: err.Error(), Alert: true,
			})
			fmt.Fprintf(os.Stderr, "bootstrap-owner REFUSED: %v\n", err)
			return 1
		}
		_, _ = adminStore.AppendAudit(context.Background(), server.AuditRecord{
			Action: "bootstrap.owner", Sub: a.Sub, Role: a.Role, Detail: "first-owner bootstrap", Alert: true,
		})
		fmt.Printf("bootstrapped owner: sub=%s role=%s\n", a.Sub, a.Role)
		return 0
	}

	// ---- CLI: install the single-use break-glass credential (VAL-RBAC-006) --
	if *breakGlass != "" {
		hash, err := server.HashBreakGlass(*breakGlass)
		if err != nil {
			logger.Error("hash break-glass", "err", err)
			return 1
		}
		if err := adminStore.SetBreakGlass(context.Background(), hash); err != nil {
			logger.Error("install break-glass", "err", err)
			return 1
		}
		logger.Info("break-glass credential installed (single-use)")
	}

	// ---- Store (seeded fixture) --------------------------------------------
	fx, err := store.Seed()
	if err != nil {
		logger.Error("seed store", "err", err)
		return 1
	}
	if *seedDevs > 0 {
		fx.ScaleDevs(*seedDevs)
	}
	if *seedEmpty {
		// 0-devs onboarding state (VAL-FLEET-015): keys/configs stay, fleet empties.
		fx.ClearFleet()
	}
	if *seedPreviewSpend {
		// Consented per-dev usage so the config-editor preview has a real
		// spend-weighted fleet delta to render (SPA config evidence seam).
		fx.SeedPreviewSpend()
	}
	// Bootstrap enrollment token (first-device / air-gapped): seed a single token
	// by its hash so a device can enroll before any admin exists. Stored hashed —
	// the plaintext is never persisted (VAL-ENROLL-002).
	if *seedToken != "" {
		sum := sha256.Sum256([]byte(*seedToken))
		if _, err := fx.Store.CreateEnrollToken(context.Background(), "bootstrap",
			hex.EncodeToString(sum[:]), time.Now().Add(24*time.Hour), "bootstrap"); err != nil {
			logger.Error("seed enroll token", "err", err)
			return 1
		}
	}

	// ---- Durable fleet-store snapshot (SEAM-STORE, revamp B3) --------------
	// With --store-db set, restore any prior snapshot (taking precedence over the
	// seeded fixture) so a restart keeps devices/consents/reports/approvals/
	// assignments/deploys. A missing/empty file is a fresh start; a corrupt file is
	// logged and tolerated (the server keeps its current seeded state). The periodic
	// flusher + a guaranteed final flush on shutdown are started below, once the
	// signal-cancel context exists. The messages DB (pull_seq cursor) is its own
	// durable SQLite file and is not duplicated here.
	if *storeDB != "" {
		if err := fx.Store.LoadSnapshotFile(*storeDB); err != nil {
			logger.Warn("load fleet-store snapshot (starting from seeded/empty state)", "path", *storeDB, "err", err)
		} else {
			logger.Info("fleet-store persistence enabled", "path", *storeDB)
		}
	}

	// Auth wiring. --dev-auth keeps the X-Dev-* header seam (transcripts). Otherwise
	// admins authenticate via the real OIDC cookie-session path (server.New enables
	// it when Admins is set and Auth is nil), with roles looked up from adminStore.
	var auth server.Authenticator
	agentID := server.AgentIdentifier(server.MTLSAgentID) // dev id from the mTLS client cert CN
	if *devAuth {
		auth = server.HeaderAuth
		agentID = server.HeaderAgentID // X-Dev-ID stand-in for transcripts without a client-cert PKI
	}

	// ---- SSO provider (SEAM-OIDC): --dev-sso mounts an in-process IdP so the
	// Auth-Code+PKCE login runs without an external IdP; production wires a
	// discovery-based provider here with zero handler change (VAL-RBAC-009).
	var oidcProvider oidc.Provider
	var fakeIDP *oidc.Fake
	if *devSSO {
		fakeIDP = oidc.NewFake("/dev-idp/authorize")
		oidcProvider = fakeIDP
	}

	// ---- Freeze signer: the emergency freeze blob is ed25519-signed on four-eyes
	// issuance (VAL-RBAC-004). The key is the SEAM-KMS online sub-key injection
	// point; here we mint an ephemeral one and log its verify key.
	freezePub, freezePriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		logger.Error("freeze signer", "err", err)
		return 1
	}
	_ = freezePub

	// ---- At-rest key (SEAM-KMS, VAL-SEC-008): resolved through the atrest
	// KeyProvider seam — env → OS keyring → ephemeral — NEVER a compiled-in
	// literal. Swapping the provider changes the key with no code change.
	atRestKey, keySrc, err := resolveAtRestKey(context.Background(), keystore.Default(), devSeam)
	if err != nil {
		logger.Error("resolve at-rest key", "err", err)
		return 1
	}
	if keySrc == "ephemeral" {
		logger.Warn("at-rest key is EPHEMERAL (no TOKENOMICS_ATREST_KEY and no OS keyring): " +
			"encrypted data will not survive a restart; configure a KMS/keyring provider for production")
	} else {
		logger.Info("at-rest key resolved", "source", keySrc)
	}

	// ---- Messages store (dev-agent TRANSPORT; Body AES-GCM at rest) --------
	msgPath := *messagesDB
	if msgPath == "" {
		msgPath = filepath.Join(os.TempDir(), "tokenomicsd-messages.db")
	}
	messages, err := store.OpenMessageDB(msgPath, atRestKey)
	if err != nil {
		logger.Error("open messages db", "err", err)
		return 1
	}
	defer messages.Close()
	logger.Info("messages store", "path", msgPath)

	// ---- TLS1.3-minimum, HTTP/2 --------------------------------------------
	cert, err := loadOrGenerateCert(*certFile, *keyFile)
	if err != nil {
		logger.Error("tls cert", "err", err)
		return 1
	}
	// The server's own SPKI pin (base64 sha256) — an operator/agent pins this
	// out-of-band with `agent enroll --pin` (ADR-S30). We log it at startup.
	serverSPKI, err := leafSPKI(cert)
	if err != nil {
		logger.Error("server spki", "err", err)
		return 1
	}

	// ---- Device CA (RES-15): mints/renews agent mTLS certs -----------------
	deviceCA, err := ca.New()
	if err != nil {
		logger.Error("device ca", "err", err)
		return 1
	}

	// ---- Online SUB-KEY signer (verified-rollback re-sign, VAL-SIGN-004) ----
	// The air-gapped ROOT key is NEVER loaded here (VAL-SIGN-003) — routine
	// DesiredState + rollback re-signing are online sub-key work (ADR-S29). The
	// fixture provides the deploy sub-key; SEAM-KMS wires a KMS-held key in prod.
	subKeyID, subKeyPriv := fx.SubKeySigner()
	subSigner, err := sign.NewSubKeySigner(subKeyID, subKeyPriv)
	if err != nil {
		logger.Error("sub-key signer", "err", err)
		return 1
	}

	srv := server.New(server.Config{
		Store:       fx.Store,
		Auth:        auth,
		Messages:    messages,
		AgentID:     agentID,
		Logger:      logger,
		CA:          deviceCA,
		ServerSPKI:  serverSPKI,
		RootPub:     []ed25519.PublicKey{fx.RootPub},
		Signer:      subSigner,
		CertDays:    *certDays,
		RateLimit:   server.DefaultAgentRate,  // per-cert token bucket (VAL-SEC-017)
		EnrollLimit: server.DefaultEnrollRate, // per-source-IP enroll flood bound (VAL-SEC-018)

		// RBAC / SSO (this track).
		Admins:       adminStore,
		OIDC:         oidcProvider,
		FreezeSigner: freezePriv,
	})

	// ---- Periodic-deploy scheduler (§B): the server-side loop that fires
	// periodic assignments on their cadence (VAL-DEPLOY-008). The SPA runs no
	// timer. It stops on graceful drain (srv.Drain closes the SSE-stop channel).
	srv.StartDeployScheduler(context.Background(), 30*time.Second)

	// ---- Retention sweeper (mission-003, VAL-ORG-005A/B): the server-side loop
	// that makes the org-settings retention knobs TRUE — each tick re-reads the
	// settings live, purges report rows past usage_days (store.PurgeExpired), and
	// moves the messages window (MessageDB.SetMaxAge) per messages_days. Applied
	// once at start so a restored snapshot is swept at boot. Stops on drain.
	srv.StartRetentionSweeper(context.Background(), 0)

	// ---- Top-level handler: /v1 API + embedded SPA at / --------------------
	top := http.NewServeMux()
	top.Handle("/v1/", srv.Handler())
	if fakeIDP != nil {
		// In-process OIDC IdP authorize endpoint (SEAM-OIDC stand-in, --dev-sso).
		top.HandleFunc("/dev-idp/authorize", devIDP(fakeIDP))
	}
	if *devEventsFlag {
		// Synthetic fleet-event injector (SPA live-stream test seam, --dev-events).
		top.HandleFunc("/dev-events/emit", devEvents(srv, fx.Store))
	}
	spaSub, err := fs.Sub(spaFS, "spa")
	if err != nil {
		logger.Error("embed spa", "err", err)
		return 1
	}
	// The SPA is served under the strict CSP with history-API fallback and
	// immutable caching for the content-hashed bundle (VAL-SPA-017).
	spaSrv, err := spaHandler(spaSub, "")
	if err != nil {
		logger.Error("spa handler", "err", err)
		return 1
	}
	top.Handle("/", spaSrv)

	// FRONTEND V2 (web2/, FRONTEND-V2-DESIGN.md) is served at /v2/ from its own
	// embedded bundle under the same strict CSP + auth/session. The v1 app at / is
	// untouched; deleting it is a later decision once v2 is blessed.
	if spa2Sub, err := fs.Sub(spa2FS, "spa2"); err == nil {
		if spa2Srv, err := spaHandler(spa2Sub, "/v2"); err == nil {
			top.Handle("/v2/", spa2Srv)
		} else {
			logger.Error("spa2 handler", "err", err)
			return 1
		}
	} else {
		logger.Error("embed spa2", "err", err)
		return 1
	}

	tlsCfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,           // <1.3 handshakes are refused (VAL-SEC-001)
		Certificates: []tls.Certificate{cert},    //
		NextProtos:   []string{"h2", "http/1.1"}, // negotiate HTTP/2 for SSE
		// Any presented client cert is verified against the device mini-CA pool at
		// the TLS layer (VAL-SEC-002): a cert that does not chain to the mini-CA
		// fails the handshake and never reaches a handler. Enroll (first contact)
		// presents NO cert and is allowed through; agent DATA routes then require a
		// verified cert in-handler (requireAgent → 401 when none). VerifyClientCertIfGiven
		// (not RequireAndVerify) is what lets certless enroll and cert-required agent
		// traffic share one listener.
		ClientAuth: tls.VerifyClientCertIfGiven,
		ClientCAs:  deviceCA.Pool(),
		// The serial-denylist is checked on EVERY handshake as the authoritative
		// real-time revocation mechanism (VAL-SEC-003, ADR-S22): a revoked serial is
		// refused before any route runs, on any agent route, not just renew.
		VerifyConnection: denylistVerifier(fx.Store, logger),
	}
	logger.Info("device enrollment ready", "server_spki", serverSPKI, "cert_days", *certDays)

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           top,
		TLSConfig:         tlsCfg,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	// On shutdown, signal SSE handlers to close so the drain completes promptly.
	httpSrv.RegisterOnShutdown(srv.Drain)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		logger.Error("listen", "err", err)
		return 1
	}

	// SIGTERM/SIGINT → graceful drain.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	// Fleet-store persistence: debounced periodic snapshot until ctx cancels, plus a
	// deferred synchronous final flush that covers EVERY return path (clean drain or
	// serve error). The skip-if-unchanged hash makes the redundant final flush a
	// no-op when the periodic one already captured the latest state.
	if *storeDB != "" {
		fx.Store.StartPersistence(ctx, *storeDB, storeFlushInterval, func(err error) {
			logger.Warn("fleet-store snapshot flush", "path", *storeDB, "err", err)
		})
		defer func() {
			if err := fx.Store.WriteSnapshotFile(*storeDB); err != nil {
				logger.Error("final fleet-store snapshot flush", "path", *storeDB, "err", err)
			}
		}()
	}

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", ln.Addr().String(), "tls", "1.3+")
		// Empty cert/key args because TLSConfig.Certificates is set.
		err := httpSrv.ServeTLS(ln, "", "")
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	select {
	case err := <-serveErr:
		if err != nil {
			logger.Error("serve", "err", err)
			return 1
		}
		return 0
	case <-ctx.Done():
		logger.Info("signal received, draining")
	}

	// Graceful shutdown: stop accepting, finish in-flight, close SSE.
	shutCtx, cancel := context.WithTimeout(context.Background(), *drainTimeout)
	defer cancel()
	if err := httpSrv.Shutdown(shutCtx); err != nil {
		logger.Error("shutdown", "err", err)
		return 1
	}
	<-serveErr // let ServeTLS unwind
	logger.Info("drained cleanly")
	return 0
}

// isLoopbackAddr reports whether addr binds ONLY the loopback interface. A bare
// or wildcard host (":8443", "0.0.0.0:…", "[::]:…") is NOT loopback — it exposes
// the port on every interface — and neither is a DNS name we cannot prove is
// loopback. It errors only when addr is not a valid host:port.
func isLoopbackAddr(addr string) (bool, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false, err
	}
	switch host {
	case "":
		return false, nil // ":8443" → all interfaces
	case "localhost":
		return true, nil
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false, nil // a non-localhost DNS name is not provably loopback
	}
	return ip.IsLoopback(), nil
}

// devSeamBanner is the loud multi-line stderr warning printed when a dev auth
// seam is allowed to run (always on loopback). It names the seam and its risk so
// an operator can never miss that admin auth is being bypassed on this instance.
func devSeamBanner(devAuth, devSSO bool, addr string) string {
	var seam string
	switch {
	case devAuth && devSSO:
		seam = "--dev-auth (X-Dev-* header trust) + --dev-sso (in-process IdP)"
	case devAuth:
		seam = "--dev-auth (X-Dev-* header trust)"
	default:
		seam = "--dev-sso (in-process IdP)"
	}
	return "\n" +
		"=====================================================================\n" +
		"  WARNING: DEV AUTH SEAM ENABLED — NOT FOR PRODUCTION\n" +
		"  seam:  " + seam + "\n" +
		"  bind:  " + addr + " (loopback only)\n" +
		"  risk:  real admin authentication is bypassed; any caller that can\n" +
		"         reach this port gets full control-plane privilege.\n" +
		"=====================================================================\n\n"
}

// atRestKeyService/Account name the OS-keyring entry holding the at-rest key.
const (
	atRestKeyService = "tokenomics-atrest"
	atRestKeyAccount = "control-plane"
)

// resolveAtRestKey obtains the 32-byte at-rest encryption key through the atrest
// KeyProvider seam (SEAM-KMS, VAL-SEC-008), in order: (1) TOKENOMICS_ATREST_KEY
// env; (2) the OS keyring kc (a persistent random key, minted on first run); (3)
// an ephemeral random key. No key material is compiled in — swapping the provider
// changes the key with no code change. It returns the key and a source label for
// logging. The ephemeral fallback is a DEV-ONLY convenience: an ephemeral key
// makes the messages DB undecryptable after a restart, so outside a dev seam
// (devSeam=false) a missing key is fatal rather than silently ephemeral.
func resolveAtRestKey(ctx context.Context, kc keystore.Keychain, devSeam bool) (key []byte, source string, err error) {
	// 1) Environment (an honest SEAM-KMS backend).
	if k, e := (atrest.EnvProvider{}).Key(ctx); e == nil {
		return k, "env", nil
	} else if !errors.Is(e, atrest.ErrNoKey) {
		return nil, "", e
	}
	// 2) OS keyring: fetch, or mint+store a fresh random key on first run.
	if kc.Available() {
		if raw, e := kc.Get(atRestKeyService, atRestKeyAccount); e == nil {
			if k, de := atrest.KeyFromText(string(raw)); de == nil {
				return k, "keyring", nil
			}
		}
		fresh, e := atrest.NewRandomKey()
		if e != nil {
			return nil, "", e
		}
		if e := kc.Set(atRestKeyService, atRestKeyAccount, []byte(atrest.KeyToText(fresh))); e == nil {
			return fresh, "keyring", nil
		}
		// keyring write failed → fall through to ephemeral.
	}
	// 3) Ephemeral fallback — allowed ONLY behind a dev seam. Outside dev an
	// ephemeral key silently makes the messages DB undecryptable after a restart
	// (VAL-SEC-008), so refuse to start and tell the operator how to provide a key.
	if !devSeam {
		return nil, "", fmt.Errorf("no at-rest key available: set %s (hex/base64, %d bytes) or "+
			"configure an OS keyring; refusing to start with an ephemeral key outside a dev seam "+
			"(--dev-auth/--dev-sso) because it makes the messages DB undecryptable after a restart",
			atrest.EnvKeyVar, atrest.KeyBytes)
	}
	k, e := atrest.NewRandomKey()
	if e != nil {
		return nil, "", e
	}
	return k, "ephemeral", nil
}

// denylistVerifier builds a tls.Config.VerifyConnection callback that refuses a
// handshake presenting a client cert whose serial is on the store's revocation
// denylist (VAL-SEC-003). A handshake presenting no client cert (enroll first
// contact, or a --dev-auth header client) is allowed through — per-route
// requireAgent gates the agent DATA routes. The lookup is one indexed map read on
// the hot handshake path.
func denylistVerifier(st store.Store, logger *slog.Logger) func(tls.ConnectionState) error {
	return func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return nil // no client cert → not an agent handshake to revoke
		}
		leaf := cs.PeerCertificates[0]
		serial := ca.SerialHex(leaf)
		deny, err := st.IsCertDenylisted(context.Background(), serial)
		if err != nil {
			// Fail-open keeps the fleet reachable during a store fault, but a fault
			// re-admits a revoked cert — so it is logged, never silent (VAL-SEC-003).
			logger.Warn("denylist lookup failed on handshake (fail-open)",
				"cn", leaf.Subject.CommonName, "serial", serial, "err", err)
			return nil
		}
		if deny {
			return errors.New("client certificate serial is revoked (denylist)")
		}
		return nil
	}
}

// leafSPKI returns the base64(sha256(SPKI)) pin of a TLS cert's leaf — the value
// an agent pins out-of-band with `agent enroll --pin` (ADR-S30).
func leafSPKI(cert tls.Certificate) (string, error) {
	leaf := cert.Leaf
	if leaf == nil {
		if len(cert.Certificate) == 0 {
			return "", errors.New("cert has no leaf")
		}
		parsed, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			return "", err
		}
		leaf = parsed
	}
	return ca.SPKISHA256(leaf), nil
}

// loadOrGenerateCert loads a cert/key pair when both files are given, else it
// generates an ephemeral self-signed ECDSA cert (dev/self-signed mode) so the
// binary can boot a TLS1.3 listener without external material. Production wires
// real certs (or an ACME/PKI seam).
func loadOrGenerateCert(certFile, keyFile string) (tls.Certificate, error) {
	if certFile != "" && keyFile != "" {
		return tls.LoadX509KeyPair(certFile, keyFile)
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "tokenomicsd-dev"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, nil
}
