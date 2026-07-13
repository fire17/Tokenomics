package server

import (
	"context"

	"tokenomics/internal/audit"
)

// Unified server event bus (revamp B3). Before it, a state mutation fanned itself
// out by hand: a direct s.hub.Publish for the admin SSE stream, a separate
// s.nudge.publish/broadcast for the agent stream, and an ad-hoc s.store.AppendAudit
// for the audit trail — three call sites per mutation, each easy to forget or
// diverge. The bus collapses that to ONE publish of a typed Event; three
// registered sinks (SSE fleet fan-out, agent nudge dispatch, durable audit) each
// decide whether/how to handle it from the event's routing fields.
//
// The bus sits above ONE hub type — eventHub — and reuses it as the sink
// backend for both audiences: the fleet SSE stream is one eventHub instance,
// and nudgeHub keys a per-dev eventHub instance per agent (VAL-EVENTBUS-001),
// so both keep the exact monotonic-id + 1024-replay semantics. Adding a
// fourth subscriber later (metrics, webhook) is one subscribe call, no mutation
// site touched.
//
// VAL-SAFETY-001: an Event carries only structural routing + already-safe
// payloads; a caller must never place a secret-shaped string in Detail/Payload
// (the same rule that has always bound the hub payloads it wraps).

// Event is one state mutation, typed once and routed to any combination of the
// three audiences. Zero fields mean "not this audience": an Event with only
// Fleet set is SSE-only; only NudgeDevs set is agent-only; only Audit set is a
// pure audit row. FleetName/NudgeName default to Kind; NudgePayload defaults to
// Payload — so a same-name, same-body event (inbox, freeze) sets just Kind +
// Payload once.
type Event struct {
	// Semantic identity — the audit action verb and the log key. For SSE-named
	// events (rollout) Kind is the audit action while FleetName is the stream name.
	Kind   string
	Actor  string            // audit actor ("" only when Audit is false)
	Role   string            // audit actor role; "" → "system"
	Target string            // audit target (addressed resource)
	Detail map[string]string // audit detail — correlation ids only, never a secret

	// Admin SSE fleet fan-out (/v1/fleet/events).
	Fleet     bool
	FleetName string // SSE event name; "" → Kind
	Payload   any    // SSE payload (also the nudge payload when NudgePayload is nil)

	// Agent nudge dispatch (/v1/nudge). NudgeDevs targets specific devs;
	// NudgeBroadcast fans to every open stream (fleet-wide freeze).
	NudgeDevs      []string
	NudgeBroadcast bool
	NudgeName      string // nudge event name; "" → Kind
	NudgePayload   any    // "" → Payload

	// Durable, hash-chained audit trail.
	Audit bool
}

// busResult carries the backend-assigned monotonic ids back to callers that need
// them (PublishFleetEvent's SSE id feeds the dev-events relay + tests; PublishNudge
// returns the nudge id). Sinks that do not fire leave their field zero.
type busResult struct {
	fleetID int64
	nudgeID int64
	// auditEntry is the SEALED audit row this publish appended (seq + entry_hash), or
	// nil when the event was not auditable. auditSink used to discard it, which forced
	// anyone needing the sealed row — a savings receipt must anchor to its seq and
	// entry_hash, or it is not an anchor — to call store.AppendAudit directly. That is
	// precisely the ad-hoc second write path this bus exists to abolish (VAL-AUDIT-002),
	// and a second path is how two audit behaviors drift apart. The bus is synchronous
	// and already hands ids back through this struct, so it hands the entry back too.
	auditEntry *audit.Entry
}

// eventSink is one subscriber. It inspects the event's routing and, if addressed,
// dispatches to its backend and records any assigned id in res.
type eventSink func(ctx context.Context, ev Event, res *busResult)

// eventBus fans one published Event out to every registered sink in order.
type eventBus struct {
	sinks []eventSink
}

func newEventBus() *eventBus { return &eventBus{} }

// subscribe registers a sink. Order is registration order (SSE, nudge, audit) —
// backends are independent, so order is not load-bearing beyond determinism.
func (b *eventBus) subscribe(s eventSink) { b.sinks = append(b.sinks, s) }

// publish delivers ev to every sink once and returns the backend ids assigned.
func (b *eventBus) publish(ctx context.Context, ev Event) busResult {
	var res busResult
	for _, s := range b.sinks {
		s(ctx, ev, &res)
	}
	return res
}

// fleetSink dispatches to the admin SSE eventHub (unchanged replay ring).
func (s *Server) fleetSink(_ context.Context, ev Event, res *busResult) {
	if !ev.Fleet {
		return
	}
	name := ev.FleetName
	if name == "" {
		name = ev.Kind
	}
	res.fleetID = s.hub.Publish(name, marshalEvent(ev.Payload))
}

// nudgeSink dispatches to the per-dev agent nudgeHub. A broadcast fans to every
// open stream; otherwise each listed dev gets the event on its own replay stream.
func (s *Server) nudgeSink(_ context.Context, ev Event, res *busResult) {
	if !ev.NudgeBroadcast && len(ev.NudgeDevs) == 0 {
		return
	}
	name := ev.NudgeName
	if name == "" {
		name = ev.Kind
	}
	payload := ev.NudgePayload
	if payload == nil {
		payload = ev.Payload
	}
	data := marshalEvent(payload)
	if ev.NudgeBroadcast {
		s.nudge.broadcast(name, data)
		return
	}
	for _, dev := range ev.NudgeDevs {
		res.nudgeID = s.nudge.publish(dev, name, data)
	}
}

// auditSink appends one hash-chained audit row. It is the single auditFromEvent
// write path (VAL-AUDIT-002): the admin-mutation middleware and every system
// emitter (rollout ring transitions, periodic deploys) funnel here, so actor /
// role / action / target are recorded identically regardless of origin.
func (s *Server) auditSink(ctx context.Context, ev Event, res *busResult) {
	if !ev.Audit || s.store == nil {
		return
	}
	role := ev.Role
	if role == "" {
		role = "system"
	}
	entry, err := s.store.AppendAudit(ctx, ev.Actor, role, ev.Kind, ev.Target, ev.Detail)
	if err != nil {
		s.log.ErrorContext(ctx, "audit append failed", "err", err, "action", ev.Kind)
		return
	}
	res.auditEntry = &entry // the sealed row, for callers that must anchor to it
}
