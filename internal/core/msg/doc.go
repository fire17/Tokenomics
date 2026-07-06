// Package msg is the canonical messaging substrate (RES-2 owner).
//
// # Message and SealedBody
//
// Message is the core type: a server-stamped, sequenced message with optional
// recommendations and ratings. Seq is int64 where 0 denotes an unsent local
// record and ≥1 denotes a server-acked record on a thread. Body is opaque from
// day one to support E2E sealing (envelope_v "2") without migration.
//
// SealedBody is the inner payload carrier (RES-14, RES-20). All fields are
// omitempty; Choices is opaque json.RawMessage forwarded verbatim (so msg
// never imports social — T5 marshals its whitelisted SharedChoices into it,
// core stores/forwards the bytes untouched). At envelope_v "2", Rec/Rating
// migrate from Message top-level into SealedBody; DecodeBody is the
// fuzz-hardened decoder (256 KB cap first, then parse — FuzzMessageBody).
// Message.Validate is the cheap-gate run at BOTH send (Enqueue) and ingest
// (P16): schema, thread grammar, body cap, envelope rules, rating bounds, and
// the registered kind's Validate hook.
//
// # Thread ids
//
// The §3.3 grammar: "admin:<dev>", "peer:<a>+<b>" (dev ids sorted, so the id
// is argument-order independent), "suggestion:<slug>" (registry.Slugify).
// Use AdminThread/PeerThread/SuggestionThread to derive them and
// ValidateThreadID to check one; unknown "<kind>:<rest>" grammars are
// accepted opaquely (forward-compat).
//
// # Kind registry and msg.Register
//
// Kind is an extensible registry (ADR-M7, P2/P24). Register installs a
// KindSpec — Persisted, NotifyBadge (does an inbound of this kind bump the
// unread badge?), and an optional Validate cheap-gate hook — at INIT TIME
// ONLY: call it from init() or startup wiring, before any concurrent
// Resolve/Ingest runs; duplicates panic. That is the whole integration
// contract: spine registers admin-msg/system-notice, T5-social registers its
// kinds, all with zero core edit, e.g.
//
//	func init() {
//		msg.Register("admin-msg", msg.KindSpec{
//			Name: "admin-msg", Doc: "…", Persisted: true, NotifyBadge: true,
//		})
//	}
//
// Built-in kinds (DESIGN §4 default table): chat, feedback (rating 1..5 +
// experience ≤4 KB), suggestion, share (both carrying registry.Recommendation
// VERBATIM via SealedBody.Rec/.Recs — no third schema, RES-17), plus
// friend-msg (opaque social-owned control frame; does not badge) and
// rec-share. Unknown kinds are forward-compatible: stored opaquely, counted
// (msg_unknown_kind_total), badged ("N new messages this version can't
// display"), and NEVER rejected (P20) — registration adds semantics, it is
// not required for ingest.
//
// # Store: append-only log + atomic index
//
// Store is the local NDJSON store (DESIGN §8 ndjsonStore): messages.ndjson is
// an append-only log — O(1) line-atomic appends through the safeio escape
// guard, NEVER rewritten on the hot path — and messages-index.json is the
// small mutable Index (read cursors, unread counters, outbox refs, the
// 4096-UUID dedupe ring, health counters) written only via
// safeio.WriteConfigFileAtomic (temp-then-rename), so a crash mid-write never
// half-writes state (P15). Load tolerates old schema versions (up-convert),
// skips future versions and corrupt or crash-truncated lines (skip+log,
// P13/P20), and repairs an unterminated trailing line so the next append
// cannot glue onto it.
//
// Enqueue is the gated send path (validates, refuses at the outbox cap —
// chat is never shed); Ingest applies inbound server messages (dedupe on
// client_uuid ring + per-thread monotonic seq, unknown-kind log+ack, badge
// advance, one atomic index write per batch); MarkRead advances the
// monotonic per-thread read cursor; Unread returns the O(1) Badge.
//
// Caps and retention (P10): per-thread 1000 messages, 90-day retention,
// 64 MB total with oldest-thread trim — enforced by CompactIfNeeded, the
// threshold-triggered compaction that rewrites the log atomically at Load or
// an idle tick, never per message, recomputing Unread from survivors while
// preserving ReadUpTo monotonically.
//
// # Observability
//
// Health() samples the P17 block lazily — counters msg_enqueue_total,
// msg_ingest_total, msg_dedupe_hit_total, msg_unknown_kind_total,
// msg_compaction_total (persisted in the index, cumulative across one-shot
// runs) plus gauges msg_queue_depth, msg_unread_total, and msg_sync_age_s.
// It is surfaced by the headless `tokenomics msg inbox --json` health block
// and must never be computed inside a TUI View/render path.
package msg
