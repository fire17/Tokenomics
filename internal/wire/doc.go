// Package wire is the stdlib-only leaf transport package for the dev-agent
// spine protocol (RES-1 / ADR-S16 / ADR-20).
//
// # Mirrors, not imports
//
// wire carries the on-the-wire shapes the agent, the server, and the admin SPA
// exchange. It is a LEAF: it imports ONLY the Go standard library plus
// internal/core/registry (the one place the mirrored *registry.Recommendation
// pointer is unavoidable, RES-2). It never imports internal/core/msg,
// internal/core/policy, internal/core/engine, or any other track's package.
// Instead it MIRRORS those shapes field-for-field:
//
//   - wire.Message           mirrors msg.Message            (owner: messaging, RES-2)
//   - wire.Policy            mirrors policy.Policy           (owner: headless)
//   - wire.SensitivityPolicy mirrors policy.SensitivityPolicy (owner: headless, RES-4)
//
// The mirror discipline keeps the wire contract free of import cycles and lets
// the transport version independently of the core types. Parity between a mirror
// and its owner is pinned by a separate T2-owned golden (e.g. wire.Message ≡
// msg.Message) that lands with the owning package; this package ships an
// independent shape golden transcribed from the owner design so drift is caught
// even before the owner package exists.
//
// # Versioning + forward tolerance
//
// Every wire record carries a schema_version (currently SchemaVersion). Readers
// tolerate old versions and unknown fields; writers emit current. An unrecognized
// Envelope Kind, SSE event name, or message kind is NEVER rejected — it decodes
// cleanly with the unknown value preserved so the caller can log-and-ack,
// preserving forward compatibility (ADR-18).
//
// # Signing
//
// DesiredState and TrustBundle are signed units. Sig is an ed25519 signature over
// the canonical JSON of every field except Sig itself. Sign/Verify round-trip and
// canonical-JSON determinism (no map fields in the signed shapes) make signature
// verification stable across processes.
package wire

// SchemaVersion is the current wire schema version string. It is emitted by
// writers and is the version readers treat as "current"; any other value is
// tolerated (log+ack), never rejected (see KnownSchemaVersion).
const SchemaVersion = "1"

// KnownSchemaVersion reports whether v is a wire schema version this build treats
// as current. An empty version (a zero-value / legacy record) and the current
// SchemaVersion are both "known"; every other value is tolerated by the decoders
// but reported here as not-current so a caller may log it.
func KnownSchemaVersion(v string) bool {
	return v == "" || v == SchemaVersion
}
