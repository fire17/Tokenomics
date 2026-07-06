// Package server is the central control-plane HTTP substrate: the /v1 router, the
// middleware chain (panic recovery, request-id, structured logging, body-size
// caps), health/readiness, and the handlers every /v1 admin route mounts on. It
// consumes the stdlib-only wire mirror and the store abstraction; the real TLS
// server binary lives in cmd/tokenomicsd.
//
// Auth transport (OIDC-Auth-Code+PKCE for admins, mTLS for agents) is the
// adjacent spine-security track and an explicit non-goal here: this package
// takes an Authenticator seam (SEAM-AUTH) and implements the REAL RBAC decisions
// (capability gating, the Auditor skill-content carve-out, four-eyes) on top of
// whatever principal that seam yields.
package server
