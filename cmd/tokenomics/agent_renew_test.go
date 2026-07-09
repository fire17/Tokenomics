package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"tokenomics/internal/enroll"
)

// rtFunc adapts a function to an http.RoundTripper so the renew exchange can be
// exercised without binding a socket (the sandbox forbids bind).
type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func renewTmpFiles(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	outF, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	errF, err := os.CreateTemp(t.TempDir(), "err")
	if err != nil {
		t.Fatal(err)
	}
	return outF, errF
}

// doRenew forwards the CSR to /v1/renew and decodes the reissued cert.
func TestDoRenew_DecodesRenewedCert(t *testing.T) {
	want := enroll.RenewResponse{Cert: "CERTPEM", CA: "CAPEM", DevID: "dev-abc", VersionFloor: 42}
	var gotPath, gotCSR string
	client := &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		gotPath = r.URL.Path
		var req enroll.RenewRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotCSR = req.CSR
		b, _ := json.Marshal(want)
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(string(b))),
			Header:     make(http.Header),
		}, nil
	})}
	got, err := doRenew(client, "https://host:8443", "dev-abc", "CSRPEM")
	if err != nil {
		t.Fatalf("doRenew err: %v", err)
	}
	if gotPath != "/v1/renew" {
		t.Errorf("path = %q, want /v1/renew", gotPath)
	}
	if gotCSR != "CSRPEM" {
		t.Errorf("csr forwarded = %q, want CSRPEM", gotCSR)
	}
	if got.Cert != want.Cert || got.DevID != want.DevID || got.VersionFloor != want.VersionFloor {
		t.Errorf("renew response = %+v, want %+v", got, want)
	}
}

// A non-200 (e.g. a denylisted serial 403) is a hard error, never a silent cert.
func TestDoRenew_Non200IsError(t *testing.T) {
	client := &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusForbidden,
			Body:       io.NopCloser(strings.NewReader("certificate is revoked")),
			Header:     make(http.Header),
		}, nil
	})}
	if _, err := doRenew(client, "https://host:8443", "", "CSRPEM"); err == nil {
		t.Fatal("doRenew on 403 = nil error, want error")
	}
}

// The verb is wired: a missing --server is a usage error (exit 2) before any I/O.
func TestRunAgentRenew_MissingServerIsUsageExit2(t *testing.T) {
	outF, errF := renewTmpFiles(t)
	if code := runAgentRenew([]string{}, outF, errF); code != 2 {
		t.Fatalf("renew without --server exit=%d, want 2", code)
	}
}
