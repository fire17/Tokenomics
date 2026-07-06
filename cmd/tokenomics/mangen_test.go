package main

import (
	"bytes"
	"flag"
	"os"
	"regexp"
	"testing"
)

// thDate matches the cosmetic date in the .TH line so drift detection ignores it
// (the date changes daily; only flag/command drift should fail the gate).
var thDate = regexp.MustCompile(`(?m)^(\.TH TOKENOMICS 1 )"[0-9-]+"`)

func normalizeMan(b []byte) []byte {
	return thDate.ReplaceAll(b, []byte(`$1"DATE"`))
}

// TestManPage_InSyncWithFlagRegistry enforces VAL-DOCS-001: man/tokenomics.1 is
// generated from the SAME registerFlags the CLI parses, so it can never silently
// drift from the shipped flag set. It regenerates the page in-process (identical to
// `tokenomics __gen-man` / `make man`) and byte-compares the committed page,
// ignoring only the cosmetic .TH date. This runs under `go test ./...` (= make test
// = make ci) — the drift gate without touching the VAL-LINT-005 canonical ci line.
func TestManPage_InSyncWithFlagRegistry(t *testing.T) {
	committed, err := os.ReadFile("../../man/tokenomics.1")
	if err != nil {
		t.Fatalf("read committed man page: %v (run `make man`)", err)
	}
	fs := flag.NewFlagSet("tokenomics", flag.ContinueOnError)
	registerFlags(fs) // the exact registry run() parses
	var buf bytes.Buffer
	writeMan(&buf, fs)

	if !bytes.Equal(normalizeMan(committed), normalizeMan(buf.Bytes())) {
		t.Fatalf("man/tokenomics.1 is STALE vs the flag registry — run `make man` and commit.\n"+
			"committed %d bytes, generated %d bytes", len(committed), buf.Len())
	}
}

// TestManGenVerb proves the hidden __gen-man verb dispatches and emits a page.
func TestManGenVerb(t *testing.T) {
	var buf bytes.Buffer
	code, handled := dispatchManGen([]string{"__gen-man"}, &buf)
	if !handled || code != 0 {
		t.Fatalf("dispatchManGen(__gen-man) = (%d, %v), want (0, true)", code, handled)
	}
	if !bytes.Contains(buf.Bytes(), []byte(".TH TOKENOMICS 1")) {
		t.Fatal("man output missing .TH header")
	}
	// A non-matching arg must NOT be handled (falls through to normal dispatch).
	if _, handled := dispatchManGen([]string{"report"}, &buf); handled {
		t.Fatal("dispatchManGen wrongly handled a non-__gen-man arg")
	}
}
