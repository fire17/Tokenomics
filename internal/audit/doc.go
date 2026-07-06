// Package audit is the hash-chained, append-only, tamper-evident audit log for
// privileged/admin actions (DESIGN §17, ADR-S20, P17). It is a stdlib-only leaf
// both the store and the server depend on.
//
// Each entry stores entry_hash = H(prev_hash ‖ entry): the sha256 of the previous
// entry's hash concatenated with this entry's canonical bytes. Altering or
// deleting any past entry breaks the chain from that point forward, so a
// verification pass (VerifyChain) detects exactly where the tamper occurred. The
// first entry chains from GenesisHash.
//
// The audit table is the ONE intentionally-UNBOUNDED store (the documented P10
// exception — a compliance/tamper-evidence record). Cold-storage export plus
// checkpointed truncation is the SEAM-AUDIT-ARCHIVE boundary (DESIGN §17) and is
// NOT auto-truncated in v1: unlike reports/messages/notifications (90-day rolling
// DELETE), audit rows are retained.
package audit
