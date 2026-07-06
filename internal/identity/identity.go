package identity

import (
	"context"
	"time"

	"tokenomics/internal/store"
)

// DevReader is the minimal devs-table read the provider needs. internal/store's
// Memory satisfies it directly.
type DevReader interface {
	Dev(ctx context.Context, devID string) (store.Dev, error)
}

// LiveProbe reports whether a device currently has a live stream on the SSE hub.
// nil probe ⇒ presence relies on last_seen freshness alone (degraded ⇒ offline).
type LiveProbe interface {
	Live(devID string) bool
}

// LiveFunc adapts a function to LiveProbe.
type LiveFunc func(devID string) bool

// Live implements LiveProbe.
func (f LiveFunc) Live(devID string) bool { return f(devID) }

// Handle is a resolved device identity (T5 Resolve): the opaque id plus the
// friendly name from the devs row. No PII, no host path.
type Handle struct {
	DevID string `json:"dev_id"`
	Name  string `json:"name"`
}

// Presence is a device's online/offline state (T5 Presence). A degraded read —
// no live stream and/or a stale last_seen — returns Offline, never an error.
type Presence struct {
	DevID    string    `json:"dev_id"`
	Online   bool      `json:"online"`
	LastSeen time.Time `json:"last_seen"`
}

// DefaultStaleAfter is the last_seen freshness window: a device not seen within
// this window is Offline even if a stale hub entry lingers.
const DefaultStaleAfter = 90 * time.Second

// Provider is the union Identity implementation over one enrolled dev_id. self is
// THIS process's identity (the enrolled dev_id); devs backs Resolve/Presence.
type Provider struct {
	self       string
	devs       DevReader
	live       LiveProbe
	now        func() time.Time
	staleAfter time.Duration
}

// Options configure a Provider.
type Options struct {
	SelfID     string    // this process's enrolled dev_id
	Devs       DevReader // devs-table reader (required)
	Live       LiveProbe // optional SSE liveness probe (nil ⇒ last_seen only)
	Now        func() time.Time
	StaleAfter time.Duration // 0 ⇒ DefaultStaleAfter
}

// New builds a Provider. Devs is required; the rest default safely.
func New(opts Options) *Provider {
	p := &Provider{
		self:       opts.SelfID,
		devs:       opts.Devs,
		live:       opts.Live,
		now:        opts.Now,
		staleAfter: opts.StaleAfter,
	}
	if p.now == nil {
		p.now = time.Now
	}
	if p.staleAfter <= 0 {
		p.staleAfter = DefaultStaleAfter
	}
	return p
}

// SelfID returns this process's enrolled dev_id.
func (p *Provider) SelfID() string { return p.self }

// DevID is the T4 name for SelfID — the two are identical (RES-15).
func (p *Provider) DevID() string { return p.self }

// OrgAdminThread returns the canonical org-admin thread id, "admin:<dev_id>".
func (p *Provider) OrgAdminThread() string { return "admin:" + p.self }

// Resolve returns the Handle{DevID,Name} for devID from the devs row, or an error
// when the device is unknown.
func (p *Provider) Resolve(ctx context.Context, devID string) (Handle, error) {
	d, err := p.devs.Dev(ctx, devID)
	if err != nil {
		return Handle{}, err
	}
	return Handle{DevID: d.DevID, Name: d.Name}, nil
}

// Presence reports whether devID is online. It is friends-only at the caller's
// gate (the social layer decides who may ask); here it is computed from the live
// stream AND last_seen freshness. A device is Online only when the hub reports a
// live stream and its last_seen is within the freshness window; any degraded
// signal — unknown device, no live stream, stale last_seen — is Offline, never an
// error (VAL-ENROLL-007).
func (p *Provider) Presence(ctx context.Context, devID string) Presence {
	d, err := p.devs.Dev(ctx, devID)
	if err != nil {
		return Presence{DevID: devID, Online: false}
	}
	fresh := !d.LastSeen.IsZero() && p.now().Sub(d.LastSeen) <= p.staleAfter
	streaming := p.live != nil && p.live.Live(devID)
	return Presence{DevID: devID, Online: fresh && streaming, LastSeen: d.LastSeen}
}
