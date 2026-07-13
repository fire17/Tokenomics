package store

import (
	"context"
	"time"
)

// Per-admin Levers plans (mission-003, VAL-PLAN-*). A Plan is a saved LEVER
// STACK — the shape the v2 SPA persists in localStorage today
// (web2/src/levers/logic.ts:15: {id, name, applied, sections, createdAt}) — NOT
// a policy config: deploying one requires the plan→config compile bridge
// (POST /v1/plans/{id}/compile, W-PLAN, VAL-PLAN-005).
//
// Plans are PRIVATE to their owning admin (OwnerSub): every store read is
// owner-scoped and another admin's plan id is ErrNotFound — indistinguishable
// from absent, so ids cannot be enumerated (VAL-PLAN-003).
//
// Scaffolded by W-FOUND; W-PLAN owns the routes + the compile.

// PlanApplied is one applied lever: a catalog method + the scope it is applied
// to (a section id, or "bar" for the whole bar) — the TS `Applied` shape
// (web/src/econ/sim.ts:22).
type PlanApplied struct {
	MethodID string `json:"methodId"`
	Scope    string `json:"scope"`
}

// PlanSection is one section weight row of the plan's edited section mix — the
// TS `Section` shape ({id,label,weight}).
type PlanSection struct {
	ID     string  `json:"id"`
	Label  string  `json:"label"`
	Weight float64 `json:"weight"`
}

// Plan is a persisted, per-admin lever stack (VAL-PLAN-001). The route DTO
// (camelCase createdAt in epoch-ms, matching the TS interface) is shaped by the
// handler; the store keeps typed time.Time.
type Plan struct {
	ID        string        `json:"id"`
	OwnerSub  string        `json:"owner_sub"`
	Name      string        `json:"name"`
	Applied   []PlanApplied `json:"applied"`
	Sections  []PlanSection `json:"sections"`
	CreatedAt time.Time     `json:"created_at"`
	UpdatedAt time.Time     `json:"updated_at,omitempty"`
}

// CreatePlan mints and stores a plan for p.OwnerSub. Name and OwnerSub are
// required; CreatedAt defaults to now.
func (m *Memory) CreatePlan(ctx context.Context, p Plan) (Plan, error) {
	if p.OwnerSub == "" {
		return Plan{}, errRequired("plan owner_sub")
	}
	if p.Name == "" {
		return Plan{}, errRequired("plan name")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p.ID = m.nextID("plan")
	if p.CreatedAt.IsZero() {
		p.CreatedAt = m.now()
	}
	p.UpdatedAt = p.CreatedAt
	cp := p
	m.plans[p.ID] = &cp
	m.planOrder = append(m.planOrder, p.ID)
	return p, nil
}

// Plans lists ownerSub's plans in creation order — never another admin's.
func (m *Memory) Plans(ctx context.Context, ownerSub string) ([]Plan, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []Plan{}
	for _, id := range m.planOrder {
		if p, ok := m.plans[id]; ok && p.OwnerSub == ownerSub {
			out = append(out, *p)
		}
	}
	return out, nil
}

// Plan returns ownerSub's plan by id. A plan owned by ANOTHER admin is
// ErrNotFound — same answer as absent, so existence never leaks (VAL-PLAN-003).
func (m *Memory) Plan(ctx context.Context, ownerSub, id string) (Plan, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.plans[id]
	if !ok || p.OwnerSub != ownerSub {
		return Plan{}, ErrNotFound
	}
	return *p, nil
}

// UpdatePlan replaces the named plan's content, owner-scoped by (p.OwnerSub,
// p.ID). CreatedAt is preserved; UpdatedAt is stamped.
func (m *Memory) UpdatePlan(ctx context.Context, p Plan) (Plan, error) {
	if p.Name == "" {
		return Plan{}, errRequired("plan name")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.plans[p.ID]
	if !ok || cur.OwnerSub != p.OwnerSub {
		return Plan{}, ErrNotFound
	}
	cur.Name = p.Name
	cur.Applied = append([]PlanApplied(nil), p.Applied...)
	cur.Sections = append([]PlanSection(nil), p.Sections...)
	cur.UpdatedAt = m.now()
	return *cur, nil
}

// DeletePlan removes ownerSub's plan by id (owner-scoped, ErrNotFound otherwise).
func (m *Memory) DeletePlan(ctx context.Context, ownerSub, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.plans[id]
	if !ok || p.OwnerSub != ownerSub {
		return ErrNotFound
	}
	delete(m.plans, id)
	for i, pid := range m.planOrder {
		if pid == id {
			m.planOrder = append(m.planOrder[:i], m.planOrder[i+1:]...)
			break
		}
	}
	return nil
}
