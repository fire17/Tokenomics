// Package oidc is the SSO seam for admin authentication: the OpenID Connect
// Authorization-Code + PKCE flow the control-plane admin routes gate on
// (SSO, §7 / ADR-S9). It is deliberately transport-agnostic — a Provider yields
// an authorize-redirect URL and exchanges an authorization code for verified
// identity Claims, and the internal/server package turns those Claims into a
// cookie session.
//
// Two Provider implementations ship:
//
//   - Fake is an in-process authorization server used by tests and the real-binary
//     HTTP transcript (no external IdP, no network) — it implements the SAME
//     PKCE-verified code-exchange contract as a real IdP, so the login flow it
//     drives is the real flow.
//   - A production discovery-based provider (OIDC discovery + JWKS ID-token
//     verification) is the documented swap-in behind this interface (SEAM-OIDC);
//     wiring it changes no server handler.
package oidc
