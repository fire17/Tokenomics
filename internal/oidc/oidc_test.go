package oidc

import (
	"context"
	"strings"
	"testing"
)

func TestS256Challenge(t *testing.T) {
	// A known RFC 7636 Appendix B vector.
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	want := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if got := S256Challenge(verifier); got != want {
		t.Fatalf("S256Challenge = %q, want %q", got, want)
	}
}

func TestFake_PKCEHappyPath(t *testing.T) {
	f := NewFake("https://idp.example/authorize")
	f.AddUser("sub-123", "admin@example.com")

	verifier, _ := RandString(32)
	challenge := S256Challenge(verifier)

	url := f.AuthCodeURL("state-1", "nonce-1", challenge)
	if !strings.Contains(url, "code_challenge_method=S256") || !strings.Contains(url, "state=state-1") {
		t.Fatalf("AuthCodeURL missing PKCE/state params: %s", url)
	}

	code, err := f.Authorize(challenge)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	claims, err := f.Exchange(context.Background(), code, verifier)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if claims.Sub != "sub-123" || claims.Email != "admin@example.com" {
		t.Fatalf("claims = %+v", claims)
	}
}

func TestFake_PKCEVerifierMismatchRejected(t *testing.T) {
	f := NewFake("https://idp.example/authorize")
	f.AddUser("sub-123", "a@b.c")
	verifier, _ := RandString(32)
	code, _ := f.Authorize(S256Challenge(verifier))

	// A stolen code presented WITHOUT the matching verifier must fail (PKCE).
	if _, err := f.Exchange(context.Background(), code, "wrong-verifier"); err == nil {
		t.Fatal("Exchange with wrong verifier should fail")
	}
}

func TestFake_CodeIsSingleUse(t *testing.T) {
	f := NewFake("https://idp.example/authorize")
	f.AddUser("s", "e")
	verifier, _ := RandString(32)
	code, _ := f.Authorize(S256Challenge(verifier))
	if _, err := f.Exchange(context.Background(), code, verifier); err != nil {
		t.Fatalf("first exchange: %v", err)
	}
	if _, err := f.Exchange(context.Background(), code, verifier); err == nil {
		t.Fatal("second exchange of the same code should fail (one-time)")
	}
}
