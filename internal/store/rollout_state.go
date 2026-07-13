package store

import (
	"context"
	"encoding/json"
	"fmt"
)

// Rollout-state persistence (mission-003, VAL-ROLL-007). The server's live
// ring/wave engine state (server.RolloutStatus, guarded by rolloutMu) is today
// RAM-only — a restart silently loses in-flight rollouts while their deploy rows
// survive. The store persists it as OPAQUE JSON blobs keyed by rollout id: the
// shape belongs to the server (W-ROLL marshals/unmarshals RolloutStatus); the
// store only guarantees the bytes round-trip the snapshot.
//
// Scaffolded by W-FOUND; W-ROLL wires the engine's save-on-transition +
// restore-on-boot against these three methods.

// PutRolloutState upserts one rollout's opaque state blob. state must be valid
// JSON (the snapshot embeds it verbatim as json.RawMessage); invalid JSON is
// refused here rather than corrupting the whole snapshot at flush time.
func (m *Memory) PutRolloutState(ctx context.Context, id string, state []byte) error {
	if id == "" {
		return errRequired("rollout id")
	}
	if !json.Valid(state) {
		return fmt.Errorf("store: rollout state for %q is not valid JSON", id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rolloutStates[id] = append([]byte(nil), state...)
	return nil
}

// RolloutStates returns every persisted rollout state blob, keyed by rollout id
// (copies — callers cannot mutate stored state).
func (m *Memory) RolloutStates(ctx context.Context) (map[string][]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string][]byte, len(m.rolloutStates))
	for id, b := range m.rolloutStates {
		out[id] = append([]byte(nil), b...)
	}
	return out, nil
}

// DeleteRolloutState removes one rollout's persisted state (e.g. after terminal
// completion, at W-ROLL's discretion). Deleting an absent id is a no-op.
func (m *Memory) DeleteRolloutState(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.rolloutStates, id)
	return nil
}
