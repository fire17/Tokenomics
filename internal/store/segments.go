package store

import (
	"context"
	"time"
)

// Device tags + dynamic segments (mission-003, VAL-SEG-*). A tag is a plain
// string carried on the Dev row (Dev.Tags, written only via SetDevTags). A
// segment is a NAMED, STORED, BOUNDED predicate over device attributes — the
// grammar is CLOSED (SegmentMatch below): there is no free-form expression to
// discover invalid at evaluation time (VAL-SEG-003).
//
// Scaffolded by W-FOUND; W-FLEET-SCOPE owns the resolvers (resolveTag /
// resolveSegment in its own server file), the fleet filters, and the write-time
// predicate validation + per-org bounds at the handler.

// SegmentMatch is the closed segment predicate grammar. A device matches when
// EVERY set clause holds: it carries ALL of TagsAll, at least ONE of TagsAny
// (when non-empty), belongs to TeamID (when set), and has Status (when set).
// An all-zero match is invalid at write time (an unbounded everything-predicate
// is rejected by the handler, not stored).
type SegmentMatch struct {
	TagsAny []string `json:"tags_any,omitempty"`
	TagsAll []string `json:"tags_all,omitempty"`
	TeamID  string   `json:"team_id,omitempty"`
	Status  string   `json:"status,omitempty"`
}

// Empty reports whether the predicate has no clause at all (invalid to store).
func (sm SegmentMatch) Empty() bool {
	return len(sm.TagsAny) == 0 && len(sm.TagsAll) == 0 && sm.TeamID == "" && sm.Status == ""
}

// Matches evaluates the predicate against a device row. Evaluation is dynamic:
// membership follows live device state, never a snapshot (VAL-SEG-004).
func (sm SegmentMatch) Matches(d Dev) bool {
	if sm.TeamID != "" && d.TeamID != sm.TeamID {
		return false
	}
	if sm.Status != "" && d.Status != sm.Status {
		return false
	}
	has := make(map[string]bool, len(d.Tags))
	for _, t := range d.Tags {
		has[t] = true
	}
	for _, t := range sm.TagsAll {
		if !has[t] {
			return false
		}
	}
	if len(sm.TagsAny) > 0 {
		any := false
		for _, t := range sm.TagsAny {
			if has[t] {
				any = true
				break
			}
		}
		if !any {
			return false
		}
	}
	return true
}

// Segment is a named, persisted device predicate (VAL-SEG-003).
type Segment struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Match     SegmentMatch `json:"match"`
	CreatedBy string       `json:"created_by,omitempty"`
	CreatedAt time.Time    `json:"created_at"`
}

// SetDevTags REPLACES a device's tag set (VAL-SEG-001). The handler lane owns
// input validation (tag shape, count/size bounds); the store copies the slice so
// a caller cannot mutate stored state. Unknown dev is ErrNotFound.
func (m *Memory) SetDevTags(ctx context.Context, devID string, tags []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devs[devID]
	if !ok {
		return ErrNotFound
	}
	if len(tags) == 0 {
		d.Tags = nil
	} else {
		d.Tags = append([]string(nil), tags...)
	}
	m.devs[devID] = d
	return nil
}

// CreateSegment mints and stores a segment. Name and a non-empty predicate are
// required (an everything-predicate is refused here as a hard floor; richer
// validation is the handler's).
func (m *Memory) CreateSegment(ctx context.Context, seg Segment) (Segment, error) {
	if seg.Name == "" {
		return Segment{}, errRequired("segment name")
	}
	if seg.Match.Empty() {
		return Segment{}, errRequired("segment predicate (at least one match clause)")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	seg.ID = m.nextID("seg")
	if seg.CreatedAt.IsZero() {
		seg.CreatedAt = m.now()
	}
	cp := seg
	m.segments[seg.ID] = &cp
	m.segmentOrder = append(m.segmentOrder, seg.ID)
	return seg, nil
}

// Segments lists every segment in creation order.
func (m *Memory) Segments(ctx context.Context) ([]Segment, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Segment, 0, len(m.segmentOrder))
	for _, id := range m.segmentOrder {
		if s, ok := m.segments[id]; ok {
			out = append(out, *s)
		}
	}
	return out, nil
}

// Segment returns one segment by id, or ErrNotFound.
func (m *Memory) Segment(ctx context.Context, id string) (Segment, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.segments[id]
	if !ok {
		return Segment{}, ErrNotFound
	}
	return *s, nil
}

// UpdateSegment replaces a stored segment's name/predicate by seg.ID.
func (m *Memory) UpdateSegment(ctx context.Context, seg Segment) (Segment, error) {
	if seg.Name == "" {
		return Segment{}, errRequired("segment name")
	}
	if seg.Match.Empty() {
		return Segment{}, errRequired("segment predicate (at least one match clause)")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.segments[seg.ID]
	if !ok {
		return Segment{}, ErrNotFound
	}
	cur.Name = seg.Name
	cur.Match = seg.Match
	return *cur, nil
}

// DeleteSegment removes a segment. A live rollout referencing "seg:<id>" is NOT
// touched here — the engine fails that selector closed with a recorded reason
// (VAL-SEG-003 dangling-reference clause, W-ROLL's resolver).
func (m *Memory) DeleteSegment(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.segments[id]; !ok {
		return ErrNotFound
	}
	delete(m.segments, id)
	for i, sid := range m.segmentOrder {
		if sid == id {
			m.segmentOrder = append(m.segmentOrder[:i], m.segmentOrder[i+1:]...)
			break
		}
	}
	return nil
}
