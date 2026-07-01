package main

import (
	"flag"
	"os"
	"strings"
	"testing"
)

// #5: the CLI --help usage text reflects dev-mode being ON by default (not the stale
// pre-default opt-in wording).
func TestUsage_DevDefaultOn(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "usage")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	usage(f, flag.NewFlagSet("tokenomics", flag.ContinueOnError))
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	buf, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	out := string(buf)

	if !strings.Contains(out, "--dev") {
		t.Fatalf("usage should document --dev, got:\n%s", out)
	}
	if !strings.Contains(strings.ToLower(out), "on by default") {
		t.Errorf("usage --dev wording should say dev-mode is ON by default, got:\n%s", out)
	}
	if !strings.Contains(out, "--dev=false") {
		t.Errorf("usage should tell the user how to disable dev-mode (--dev=false), got:\n%s", out)
	}
}
