package policy

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// VAL-CORE-001: policy.Parse bounds input via io.LimitReader — an at-cap valid
// document parses, a document one byte over the cap is refused with an explicit
// "too large"-class error (never a silent truncation-to-valid).
func TestPolicyParseByteCap(t *testing.T) {
	base := "version: 1\ntools:\n  - id: cship\n"
	// Pad to EXACTLY maxPolicyBytes with a trailing YAML comment line (ignored by
	// the parser), so the document is valid AND at the cap.
	pad := maxPolicyBytes - len(base)
	if pad < 2 {
		t.Fatalf("test setup: base larger than cap")
	}
	atCap := base + "# " + strings.Repeat("x", pad-2)
	if len(atCap) != maxPolicyBytes {
		t.Fatalf("test setup: atCap len %d != cap %d", len(atCap), maxPolicyBytes)
	}
	if _, err := Parse([]byte(atCap)); err != nil {
		t.Fatalf("at-cap valid document must parse, got: %v", err)
	}

	over := atCap + "x" // maxPolicyBytes + 1
	_, err := Parse([]byte(over))
	if err == nil {
		t.Fatal("document one byte over the cap must be refused")
	}
	if !strings.Contains(err.Error(), "too large") {
		t.Fatalf("want a too-large-class error, got: %v", err)
	}
}

// VAL-CORE-001: Parse's own peak allocation stays within a fixed ceiling
// independent of an arbitrarily long input — proving io.LimitReader bounds the
// read rather than slurping the whole stream.
func TestPolicyParseByteCap_BoundedAllocation(t *testing.T) {
	measure := func(inputLen int) uint64 {
		data := make([]byte, inputLen) // all-zero, over-cap → rejected before decode
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		if _, err := Parse(data); err == nil {
			t.Fatalf("input of %d bytes is over cap and must be refused", inputLen)
		}
		runtime.ReadMemStats(&m1)
		return m1.TotalAlloc - m0.TotalAlloc
	}
	small := measure(maxPolicyBytes * 4)
	large := measure(maxPolicyBytes * 32)

	// Parse reads at most ~maxPolicyBytes before rejecting; io.ReadAll's buffer
	// regrowth costs a small constant factor. 8×cap is a generous ceiling that a
	// length-scaling (unbounded) read of the 32×cap input would blow past.
	ceiling := uint64(8 * maxPolicyBytes)
	if small > ceiling {
		t.Fatalf("Parse of a 4×cap input allocated %d bytes (> ceiling %d)", small, ceiling)
	}
	if large > ceiling {
		t.Fatalf("Parse allocation scaled with input length: 32×cap allocated %d bytes (> ceiling %d)", large, ceiling)
	}
}

// buildAliasBomb builds a classic billion-laughs document: 8 levels of anchors,
// each a 10× fan-out over the previous, referenced from a real `tools:` key. Its
// full expansion is ~10^8 nodes but the source is only a few hundred bytes.
func buildAliasBomb() []byte {
	var b strings.Builder
	b.WriteString(`a0: &a0 "lol"` + "\n")
	for i := 1; i <= 8; i++ {
		fmt.Fprintf(&b, "a%d: &a%d [", i, i)
		for j := 0; j < 10; j++ {
			if j > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, "*a%d", i-1)
		}
		b.WriteString("]\n")
	}
	b.WriteString("tools: *a8\n")
	return []byte(b.String())
}

// VAL-CORE-002: policy.Parse caps YAML alias-expansion depth — an alias bomb
// returns an explicit error, within a per-call deadline and a fixed memory
// ceiling, rather than exhausting time/memory. Proves the guard is a gate, not a
// claim.
func TestPolicyParseAliasBomb(t *testing.T) {
	bomb := buildAliasBomb()
	if int64(len(bomb)) > maxPolicyBytes {
		t.Fatalf("bomb fixture (%d bytes) exceeds the byte cap; it would be caught by the WRONG guard", len(bomb))
	}

	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	start := time.Now()
	_, err := Parse(bomb)
	elapsed := time.Since(start)
	runtime.ReadMemStats(&m1)

	if err == nil {
		t.Fatal("alias bomb must be refused with an error")
	}
	if !strings.Contains(err.Error(), "billion-laughs") && !strings.Contains(err.Error(), "alias") {
		t.Fatalf("want an alias/billion-laughs error, got: %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("alias-bomb guard took %v — it must reject promptly, not detonate", elapsed)
	}
	const ceiling = 64 << 20 // 64 MiB: the compact-tree walk allocates a tiny fraction of this
	if delta := m1.TotalAlloc - m0.TotalAlloc; delta > ceiling {
		t.Fatalf("alias-bomb parse allocated %d bytes (> %d ceiling) — the guard let it expand", delta, ceiling)
	}
}
