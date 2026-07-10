package server

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/wire"
)

// VAL-EVENTBUS-001: the server runs ONE event bus. The dossier
// (revamp-A1-server-plane.md verdict E) flagged eventHub+nudgeHub as a
// duplicated hub pair (server.go:92-93, nudge.go:87 pre-unification). These
// tests pin the unification: one bus delivers every event and nudge kind to
// its subscribers, and structurally a SINGLE hub type serves both audiences.

// TestEventBusUnified_AllKindsDelivered subscribes a fleet (admin SSE)
// listener and a dev nudge listener, publishes EVERY event kind — the full
// admin set and the full agent nudge set — through the one bus, and asserts
// each subscriber receives every kind addressed to it, live and via replay.
func TestEventBusUnified_AllKindsDelivered(t *testing.T) {
	t0 := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	srv, _, _ := rolloutHarness(t, t0)
	ctx := context.Background()

	fleetKinds := []string{
		EventFleetTile, EventDevRevoked, EventRollout, EventFreeze,
		EventAssignmentChanged, EventInbox, EventRelease,
	}
	nudgeKinds := []string{wire.EventDesiredChanged, wire.EventInbox, wire.EventFreeze}

	const dev = "dev-unify"
	fleetCh, unsubFleet, _ := srv.hub.subscribe(0)
	defer unsubFleet()
	nudgeCh, unsubNudge, _ := srv.nudge.stream(dev).subscribe(0)
	defer unsubNudge()

	for _, k := range fleetKinds {
		srv.bus.publish(ctx, Event{Kind: k, Fleet: true, Payload: map[string]string{"k": k}})
	}
	for _, k := range nudgeKinds {
		srv.bus.publish(ctx, Event{Kind: k, NudgeDevs: []string{dev}, Payload: map[string]string{"k": k}})
	}

	drain := func(ch <-chan sseEvent) map[string]int {
		got := map[string]int{}
		for {
			select {
			case ev := <-ch:
				got[ev.name]++
			default:
				return got
			}
		}
	}
	fleetGot := drain(fleetCh)
	nudgeGot := drain(nudgeCh)

	for _, k := range fleetKinds {
		if fleetGot[k] != 1 {
			t.Errorf("fleet subscriber got %d %q events, want exactly 1", fleetGot[k], k)
		}
	}
	for _, k := range nudgeKinds {
		if nudgeGot[k] != 1 {
			t.Errorf("nudge subscriber got %d %q events, want exactly 1", nudgeGot[k], k)
		}
	}
	// Cross-audience isolation: nothing leaked to the other stream.
	if n := len(nudgeGot); n != len(nudgeKinds) {
		t.Errorf("nudge subscriber saw %d kinds %v, want only its %d", n, nudgeGot, len(nudgeKinds))
	}
	if n := len(fleetGot); n != len(fleetKinds) {
		t.Errorf("fleet subscriber saw %d kinds %v, want only its %d", n, fleetGot, len(fleetKinds))
	}

	// Replay path: a late subscriber (Last-Event-ID 0) replays the same kinds
	// from the one hub type's ring buffer.
	_, unsubR, replay := srv.nudge.stream(dev).subscribe(0)
	defer unsubR()
	if len(replay) != len(nudgeKinds) {
		t.Errorf("nudge replay = %d events, want %d", len(replay), len(nudgeKinds))
	}
}

// TestEventBusUnified_SingleHubType is the structural check: the server
// package declares exactly ONE hub/stream type carrying the SSE fan-out shape
// (a `subs map[int]chan sseEvent` subscriber set) — eventHub — rather than the
// former eventHub+nudgeStream duplicate pair. nudgeHub must remain a thin
// keyed index over that same type (map[string]*eventHub), not a second
// implementation.
func TestEventBusUnified_SingleHubType(t *testing.T) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read package dir: %v", err)
	}
	var files []*ast.File
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		f, err := parser.ParseFile(fset, e.Name(), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", e.Name(), err)
		}
		files = append(files, f)
	}

	isSubsField := func(f *ast.Field) bool {
		if len(f.Names) != 1 || f.Names[0].Name != "subs" {
			return false
		}
		m, ok := f.Type.(*ast.MapType)
		if !ok {
			return false
		}
		if k, ok := m.Key.(*ast.Ident); !ok || k.Name != "int" {
			return false
		}
		ch, ok := m.Value.(*ast.ChanType)
		if !ok {
			return false
		}
		v, ok := ch.Value.(*ast.Ident)
		return ok && v.Name == "sseEvent"
	}

	var hubTypes []string
	var nudgeStreamsElem string
	for _, file := range files {
		ast.Inspect(file, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, f := range st.Fields.List {
				if isSubsField(f) {
					hubTypes = append(hubTypes, ts.Name.Name)
				}
				// Capture nudgeHub.streams element type.
				if ts.Name.Name == "nudgeHub" && len(f.Names) == 1 && f.Names[0].Name == "streams" {
					if m, ok := f.Type.(*ast.MapType); ok {
						if star, ok := m.Value.(*ast.StarExpr); ok {
							if id, ok := star.X.(*ast.Ident); ok {
								nudgeStreamsElem = id.Name
							}
						}
					}
				}
			}
			return true
		})
	}

	if len(hubTypes) != 1 || hubTypes[0] != "eventHub" {
		t.Fatalf("hub types with an SSE subscriber set = %v, want exactly [eventHub] (no duplicated hub)", hubTypes)
	}
	if nudgeStreamsElem != "eventHub" {
		t.Fatalf("nudgeHub.streams element type = %q, want eventHub (per-dev streams must reuse the one hub type)", nudgeStreamsElem)
	}
}
