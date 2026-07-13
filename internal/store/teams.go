package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Teams as real entities (mission-003, VAL-TEAM-*). The Team row models the
// fleet-organization entity the SPA's fleet/org hubs render; membership is
// canonical on Dev.TeamID (one team per device), written by SetDevTeam — THE
// previously-missing production writer (VAL-TEAM-003). The derived-label RBAC
// model (Admin.Teams / Principal.CanTarget) is untouched: real Team entities are
// additive on top of it, never a replacement (VAL-TEAM-004).
//
// Scaffolded by W-FOUND; W-FLEET-SCOPE owns feature behavior on top.

// Team is a real, listable, persisted team entity (VAL-TEAM-001). Admins carries
// the subs bound as TeamAdmin over this team (the rbac_seam.Team seam shape);
// device membership is NOT denormalized here — it lives on Dev.TeamID.
type Team struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Admins    []string  `json:"admins,omitempty"`
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// CreateTeam mints and stores a team. Name is required (trimmed, non-empty).
func (m *Memory) CreateTeam(ctx context.Context, name, createdBy string) (Team, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Team{}, errRequired("team name")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	t := &Team{
		ID:        m.nextID("team"),
		Name:      name,
		CreatedBy: createdBy,
		CreatedAt: m.now(),
	}
	m.teams[t.ID] = t
	m.teamOrder = append(m.teamOrder, t.ID)
	return *t, nil
}

// Teams lists every team in creation order (deterministic listing).
func (m *Memory) Teams(ctx context.Context) ([]Team, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Team, 0, len(m.teamOrder))
	for _, id := range m.teamOrder {
		if t, ok := m.teams[id]; ok {
			out = append(out, *t)
		}
	}
	return out, nil
}

// Team returns one team by id, or ErrNotFound.
func (m *Memory) Team(ctx context.Context, id string) (Team, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.teams[id]
	if !ok {
		return Team{}, ErrNotFound
	}
	return *t, nil
}

// RenameTeam updates a team's name (VAL-TEAM-002). ErrNotFound when unknown.
func (m *Memory) RenameTeam(ctx context.Context, id, name string) (Team, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Team{}, errRequired("team name")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.teams[id]
	if !ok {
		return Team{}, ErrNotFound
	}
	t.Name = name
	return *t, nil
}

// DeleteTeam removes the team and honestly UNASSIGNS its member devices —
// members' TeamID is cleared, never left dangling at a nonexistent id and never
// deleted with the team (VAL-TEAM-002).
func (m *Memory) DeleteTeam(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.teams[id]; !ok {
		return ErrNotFound
	}
	delete(m.teams, id)
	for i, tid := range m.teamOrder {
		if tid == id {
			m.teamOrder = append(m.teamOrder[:i], m.teamOrder[i+1:]...)
			break
		}
	}
	for devID, d := range m.devs {
		if d.TeamID == id {
			d.TeamID = ""
			m.devs[devID] = d
		}
	}
	return nil
}

// SetDevTeam assigns a device to a team — THE missing Dev.TeamID production
// writer (VAL-TEAM-003). teamID "" unassigns; a non-empty teamID must name an
// existing team (ErrNotFound otherwise, so a device can never point at a team
// that does not exist). Unknown dev is ErrNotFound.
func (m *Memory) SetDevTeam(ctx context.Context, devID, teamID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devs[devID]
	if !ok {
		return ErrNotFound
	}
	if teamID != "" {
		if _, ok := m.teams[teamID]; !ok {
			return ErrNotFound
		}
	}
	d.TeamID = teamID
	m.devs[devID] = d
	return nil
}

// SetEnrollTokenTeam binds an enrollment token to a team so a device that later
// consumes it lands in that team at enroll (VAL-TEAM-006, the token-scoped
// override). teamID "" clears the binding. A non-empty teamID must name an
// existing team (ErrNotFound otherwise) so a token can never carry a dangling
// team id; an unknown token id is ErrNotFound.
func (m *Memory) SetEnrollTokenTeam(ctx context.Context, tokenID, teamID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	tok, ok := m.enrollTokens[tokenID]
	if !ok {
		return ErrNotFound
	}
	if teamID != "" {
		if _, ok := m.teams[teamID]; !ok {
			return ErrNotFound
		}
	}
	tok.TeamID = teamID
	return nil
}

// errRequired is the uniform missing-required-field error the mission-003
// entity writers share; handlers map it to 400.
func errRequired(field string) error {
	return fmt.Errorf("store: %s is required", field)
}
