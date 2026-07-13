package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAudit_BusIsTheOnlyChainWriter pins VAL-AUDIT-002 as a rule instead of a promise.
//
// eventbus.go's own header says what it is for: before it, "a state mutation fanned
// itself out by hand … an ad-hoc s.store.AppendAudit for the audit trail — three call
// sites per mutation, each easy to forget or diverge." The bus collapsed that to one
// publish. But nothing ENFORCED it, and the enforcement gap immediately produced a
// second writer: the savings-receipt handler had to call store.AppendAudit directly,
// because auditSink appended the row and then threw the SEALED entry away — and an
// anchor without its seq + entry_hash is not an anchor. The handler was right to need
// the entry; the bus was wrong to discard it.
//
// The fix was to make the bus hand the entry back (busResult.auditEntry), not to bless
// a second path. This test is what keeps it that way: the hash-chained audit log has
// exactly ONE writer, auditSink. A second writer is not a style violation — it is a
// second set of rules about what gets recorded, and the two will drift.
//
// s.admins.AppendAudit (oidcauth.go) is a DIFFERENT store — the break-glass admin
// record, not the chain — and is deliberately out of scope here.
func TestAudit_BusIsTheOnlyChainWriter(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read package dir: %v", err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") ||
			strings.HasSuffix(name, "_test.go") || name == "eventbus.go" {
			continue
		}
		src, err := os.ReadFile(filepath.Clean(name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if strings.Contains(string(src), "s.store.AppendAudit(") {
			t.Errorf("%s calls s.store.AppendAudit directly — the audit chain has ONE writer "+
				"(auditSink, eventbus.go). Publish an Event with Audit:true instead; if you need the "+
				"sealed entry (seq + entry_hash) to anchor to, read it from busResult.auditEntry.", name)
		}
	}
}
