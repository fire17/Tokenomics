package main

import (
	"net/http"

	"tokenomics/internal/oidc"
)

// devIDP mounts an in-process OIDC authorization endpoint on top of an oidc.Fake
// so the real binary can drive the whole Auth-Code+PKCE login end to end with
// `curl -L` (no external IdP) behind the --dev-sso flag. It is the SEAM-OIDC
// stand-in — production wires a discovery-based provider and drops this handler.
//
// The endpoint models the IdP's authorize step: it reads the PKCE challenge +
// state the server sent, authenticates the requested identity (?sub=&email=, dev
// convenience), mints a code bound to the challenge, and 302-redirects back to
// /v1/auth/callback with state+code — exactly what a real IdP does.
func devIDP(fake *oidc.Fake) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		state := q.Get("state")
		challenge := q.Get("code_challenge")
		sub := q.Get("login_hint")
		if sub == "" {
			sub = q.Get("sub")
		}
		if sub == "" {
			sub = "admin@corp.test"
		}
		fake.AddUser(sub, q.Get("email"))
		fake.SetActiveUser(sub)
		code, err := fake.Authorize(challenge)
		if err != nil {
			http.Error(w, "dev-idp authorize: "+err.Error(), http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, "/v1/auth/callback?state="+state+"&code="+code, http.StatusFound)
	}
}
