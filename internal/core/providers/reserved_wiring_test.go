package providers

import (
	"testing"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/usercatalog"
)

// TestReservedGuardWiring pins the dependency-inversion init: linking
// providers arms BOTH shipped-id guards — usercatalog.Reserved (authoring
// can't shadow a shipped rec) and msg.ReservedRecID (an ingested
// kind:suggestion can't either, VAL-SUGGEST-003) — against the same
// DefaultCatalog membership.
func TestReservedGuardWiring(t *testing.T) {
	for name, guard := range map[string]func(string) bool{
		"usercatalog.Reserved": usercatalog.Reserved,
		"msg.ReservedRecID":    msg.ReservedRecID,
	} {
		if guard == nil {
			t.Fatalf("%s not wired by providers init", name)
		}
		if !guard("auto-compaction") {
			t.Errorf("%s must reserve the shipped id %q", name, "auto-compaction")
		}
		if guard("definitely-not-a-shipped-rec") {
			t.Errorf("%s must not reserve an unknown id", name)
		}
	}
}
