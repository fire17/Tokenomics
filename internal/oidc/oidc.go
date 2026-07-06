package oidc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"sync"
)

// Claims is the verified identity an authorization-code exchange yields. Sub is
// the stable, IdP-issued subject (the four-eyes distinctness key and the admins
// row key); Email is informational. A Provider MUST NOT return Claims unless the
// ID token verified and the PKCE code-verifier matched.
type Claims struct {
	Sub   string
	Email string
}

// Provider is the OIDC seam. AuthCodeURL builds the authorize-endpoint redirect
// for an Auth-Code+PKCE login (S256 challenge, state, nonce); Exchange trades the
// returned code for verified Claims, requiring the matching code verifier.
type Provider interface {
	// AuthCodeURL returns the IdP authorize URL the browser is redirected to.
	AuthCodeURL(state, nonce, codeChallenge string) string
	// Exchange verifies the code against codeVerifier (PKCE S256) and returns the
	// verified identity claims, or an error.
	Exchange(ctx context.Context, code, codeVerifier string) (Claims, error)
}

// ---- PKCE helpers -----------------------------------------------------------

// RandString returns n bytes of URL-safe base64 randomness (state/nonce/verifier).
func RandString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// S256Challenge returns the PKCE S256 code_challenge for a code_verifier:
// base64url(sha256(verifier)) (RFC 7636).
func S256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// ---- Fake in-process IdP ----------------------------------------------------

// pendingAuth is a code minted by Fake.Authorize, bound to the S256 challenge it
// was issued against so Exchange can enforce PKCE.
type pendingAuth struct {
	claims        Claims
	codeChallenge string
}

// Fake is an in-process OIDC authorization server. It models a real IdP closely
// enough to exercise the whole Auth-Code+PKCE login end to end without a network:
// a directory maps a login identity to Claims, Authorize mints a one-time code
// bound to the request's PKCE challenge, and Exchange verifies the challenge
// before releasing Claims. It is for tests and local transcripts only.
type Fake struct {
	authorizeEndpoint string
	mu                sync.Mutex
	users             map[string]Claims      // login key -> claims the IdP would assert
	codes             map[string]pendingAuth // one-time authorization codes
	// activeUser is the identity the next Authorize asserts (models "the browser is
	// already signed in to the IdP as this user"). A real IdP shows a login form.
	activeUser string
}

// NewFake returns a Fake whose authorize endpoint is authorizeEndpoint (any URL;
// the browser is redirected there and the Fake's Authorize handler completes it).
func NewFake(authorizeEndpoint string) *Fake {
	return &Fake{
		authorizeEndpoint: authorizeEndpoint,
		users:             map[string]Claims{},
		codes:             map[string]pendingAuth{},
	}
}

// AddUser registers an identity the IdP can assert and makes it the active login.
func (f *Fake) AddUser(sub, email string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.users[sub] = Claims{Sub: sub, Email: email}
	f.activeUser = sub
}

// SetActiveUser selects which registered identity the next Authorize asserts.
func (f *Fake) SetActiveUser(sub string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.activeUser = sub
}

// AuthCodeURL implements Provider: it points the browser at the Fake's authorize
// endpoint with the standard query params a real IdP receives.
func (f *Fake) AuthCodeURL(state, nonce, codeChallenge string) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")
	q.Set("scope", "openid email")
	return f.authorizeEndpoint + "?" + q.Encode()
}

// Authorize models the IdP's authorize endpoint: it authenticates the active user
// and mints a one-time authorization code bound to the request's PKCE challenge.
// It returns the code the IdP redirects back with.
func (f *Fake) Authorize(codeChallenge string) (code string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.activeUser == "" {
		return "", errors.New("oidc/fake: no active user (IdP would show a login form)")
	}
	claims, ok := f.users[f.activeUser]
	if !ok {
		return "", fmt.Errorf("oidc/fake: unknown active user %q", f.activeUser)
	}
	c, err := RandString(24)
	if err != nil {
		return "", err
	}
	f.codes[c] = pendingAuth{claims: claims, codeChallenge: codeChallenge}
	return c, nil
}

// Exchange implements Provider: it burns the one-time code and releases its
// Claims only if the presented verifier hashes to the challenge the code was
// bound to (PKCE S256) — a stolen code without the verifier fails.
func (f *Fake) Exchange(_ context.Context, code, codeVerifier string) (Claims, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.codes[code]
	if !ok {
		return Claims{}, errors.New("oidc/fake: unknown or already-redeemed authorization code")
	}
	delete(f.codes, code) // one-time use
	if S256Challenge(codeVerifier) != p.codeChallenge {
		return Claims{}, errors.New("oidc/fake: PKCE verifier does not match challenge")
	}
	return p.claims, nil
}

var _ Provider = (*Fake)(nil)
