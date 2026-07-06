package main

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"tokenomics/internal/core/testutil/goldentest"
)

// VAL-GOLDEN-008: exitcodes.golden pins the apply exit-code ladder. It is
// rendered from the SAME package-level tables runApply uses (applyExitPrecedence
// + applyExitMeanings), so reordering the precedence, renaming a meaning, or
// reusing a code turns the golden red. The table freezes the current CLI codes
// 0/1/2 and reserves the headless-owned append-only ladder 3=policy-invalid,
// 4=drift, 5=converged-from-cache (offline), 6=sensitivity/non-rec, with
// precedence 2>1>3>6>4>5>0 — NOT the stale 4=converged-from-cache reading.
func TestExitcodesGolden(t *testing.T) {
	// Sanity: every code has both a precedence rank and a meaning, and the ranks
	// are a permutation (no two codes share a rank) — the ladder is well-formed.
	if len(applyExitPrecedence) != len(applyExitMeanings) {
		t.Fatalf("precedence(%d) and meanings(%d) tables disagree on the code set",
			len(applyExitPrecedence), len(applyExitMeanings))
	}
	seenRank := map[int]int{}
	for code := range applyExitMeanings {
		rank, ok := applyExitPrecedence[code]
		if !ok {
			t.Fatalf("code %d has a meaning but no precedence rank", code)
		}
		if prev, dup := seenRank[rank]; dup {
			t.Fatalf("codes %d and %d share precedence rank %d (ranks must be unique)", prev, code, rank)
		}
		seenRank[rank] = code
	}

	// Order codes by precedence, highest first — the ladder's decisive order.
	codes := make([]int, 0, len(applyExitPrecedence))
	for c := range applyExitPrecedence {
		codes = append(codes, c)
	}
	sort.Slice(codes, func(i, j int) bool {
		return applyExitPrecedence[codes[i]] > applyExitPrecedence[codes[j]]
	})

	order := make([]string, len(codes))
	for i, c := range codes {
		order[i] = fmt.Sprintf("%d", c)
	}

	var b strings.Builder
	b.WriteString("# CLI apply exit-code ladder (VAL-GOLDEN-008, RES-12 / ADR-Q11).\n")
	b.WriteString("# Append-only: codes are never reordered or reused. 0/1/2 are the current CLI\n")
	b.WriteString("# convention; 3/4/5/6 are the reserved headless apply ladder (4=drift,\n")
	b.WriteString("# 5=converged-from-cache offline — NOT the stale 4=converged-from-cache).\n")
	b.WriteString("# Lines below are <code> <meaning>, in precedence order high->low.\n")
	b.WriteString("# precedence: " + strings.Join(order, " > ") + "\n")
	for _, c := range codes {
		fmt.Fprintf(&b, "%d  %s\n", c, applyExitMeanings[c])
	}

	goldentest.Assert(t, []byte(b.String()), "exitcodes.golden")
}
