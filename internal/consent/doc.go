// Package consent is the privacy redaction chokepoint and the agent-side consent
// lifecycle (RES-8 §9, ADR-S10, P18). It is a stdlib+wire leaf — it imports only
// the wire allowlist and never a presentation/store/server package — so BOTH ends
// of the both-end consent enforcement (the agent collector and the server ingest/
// egress gate) route every field through the SAME chokepoint.
//
// The doctrine (spine DESIGN §9): consent is a PRECONDITION, not an afterthought.
// Only the enumerated wire.ReportFields ever cross the wire, and a field only
// crosses when its consent SCOPE is granted. Nothing outside the allowlist — a
// planted secret.* key, harnesses[].path, raw text — can pass, because Filter
// resolves each key's scope through wire.FieldScope and drops anything it does not
// recognize.
package consent
