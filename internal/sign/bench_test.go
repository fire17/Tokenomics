package sign_test

import (
	"testing"
	"time"

	"tokenomics/internal/sign"
)

// BenchmarkSignDesired measures the per-dev online sub-key sign latency — the
// budget is <3ms/dev (VAL-DESIRED-006, DESIGN §13).
func BenchmarkSignDesired(b *testing.B) {
	_, priv := newKey(0x44)
	s, err := sign.NewSubKeySigner("subkey-bench", priv)
	if err != nil {
		b.Fatalf("signer: %v", err)
	}
	tmpl := sampleDesired(100)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d := tmpl
		if err := s.SignDesired(&d); err != nil {
			b.Fatalf("sign: %v", err)
		}
	}
}

// TestSign_500DevFanoutBudget deploys a 500-device fan-out: each target's
// DesiredState is signed with the online sub-key, single-flight per rev. The
// budget is <3ms/dev AND <2s wall for the whole fan-out (VAL-DESIRED-006).
func TestSign_500DevFanoutBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("perf probe skipped in -short")
	}
	_, priv := newKey(0x55)
	s, err := sign.NewSubKeySigner("subkey-fanout", priv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	const devs = 500
	tmpl := sampleDesired(100)

	start := time.Now()
	for i := 0; i < devs; i++ {
		d := tmpl
		d.Rev = "rev-" + string(rune('a'+i%26)) // per-dev variation
		if err := s.SignDesired(&d); err != nil {
			t.Fatalf("sign dev %d: %v", i, err)
		}
		if d.SignedBy != "subkey-fanout" || len(d.Sig) == 0 {
			t.Fatalf("dev %d not signed", i)
		}
	}
	total := time.Since(start)
	perDev := total / devs

	if total > 2*time.Second {
		t.Fatalf("500-dev fan-out took %v, exceeds 2s", total)
	}
	if perDev > 3*time.Millisecond {
		t.Fatalf("per-dev sign %v exceeds 3ms", perDev)
	}
	t.Logf("500-dev fan-out: total=%v per-dev=%v", total, perDev)
}
