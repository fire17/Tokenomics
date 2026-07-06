// Package social implements the T5 social lane, built ON TOP of the T4 messaging
// substrate (internal/core/msg) and the spine friend edges (internal/store):
// friend-management (a client-side pure state machine + typed control frames),
// share (packing authored recs/configs into a peer share), import (classify +
// ingest a shared payload into the user catalog), and the social core types
// (summary counts, receive-consent, identity handle, anti-abuse config).
//
// Design laws honored here (from the mission contract / ADR-T5-*):
//
//   - social is NEVER the friend-state authority: SetFriend EMITS a friend-msg
//     for spine to apply; the pure Transition table here is a local mirror for
//     UX/optimistic rendering, byte-parity-pinned to spine's applier.
//   - social makes ZERO edit to internal/core/msg or internal/core/usercatalog;
//     it reuses their exported surface and FILES NEEDS-CORE seams (AddImported)
//     rather than half-building them.
//   - the sole identity authority is the server-stamped Message.From. Any
//     body-asserted identity (FriendControl.Peer, Provenance.FromDevID) is
//     ADVISORY display only and is ignored for authorization.
//
// This is a FIRST-PASS implementation: the core types and logic are real and
// honest, wired to the true substrate types, but the DI/transport layer (the
// concrete Substrate over msg.Store + the spine edge read) and the server routes
// are integrated by the orchestrator — see the package's integration notes.
package social

// SchemaVersion is the wire schema_version social stamps into every typed,
// versioned control frame it owns (FriendControl). Readers tolerate any version
// <= current and log+ack a future version (P20).
const SchemaVersion = "1"
