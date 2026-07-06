// Command tokenomicsd is the central control-plane server binary. It is a single
// static binary that:
//   - serves the /v1 API (internal/server) mounted on the store abstraction,
//   - go:embeds the admin SPA and serves it at /,
//   - listens with TLS1.3-minimum (agents mTLS / admins OIDC ride on top — the
//     spine-security track), negotiating HTTP/2 for SSE,
//   - drains gracefully on SIGTERM: stops accepting, finishes in-flight requests,
//     closes SSE streams, and exits 0 with no orphaned goroutines/fds (P6/P24).
//
// Auth transport (real OIDC/mTLS) is the adjacent spine-security track; for local
// runs and HTTP transcripts this binary offers a --dev-auth header seam
// (SEAM-AUTH) so an admin/auditor session can be exercised without the OIDC
// stack. The RBAC decisions it feeds are the real ones.
package main
