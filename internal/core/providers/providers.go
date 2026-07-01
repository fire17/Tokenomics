// Package providers holds the concrete harness/data provider stubs and the
// default recommendation catalog, and wires them into fresh registries.
//
// Stubs implement the registry interfaces so the open-closed seam is real
// (VAL-ARCH-004); the actual detection/parsing logic lands in later
// milestones. Adding a harness, data source, or recommendation here does not
// require editing any other provider.
//
// This is a core engine package (VAL-ARCH-001): it imports only the standard
// library and the core registry package, never a presentation/TUI package.
package providers

import (
	"context"

	"tokenomics/internal/core/data"
	"tokenomics/internal/core/registry"
)

// ---------------------------------------------------------------------------
// Harness provider stubs
// ---------------------------------------------------------------------------

type claudeHarness struct{}

func (claudeHarness) ID() string          { return "claude" }
func (claudeHarness) DisplayName() string { return "Claude Code" }
func (claudeHarness) Detect(ctx context.Context) (registry.HarnessDetection, error) {
	// Stub: real detection (version, plan via keychain/oauthAccount) lands in
	// the detection milestone. Degrade to absent rather than guess.
	return registry.HarnessDetection{}, nil
}

type codexHarness struct{}

func (codexHarness) ID() string          { return "codex" }
func (codexHarness) DisplayName() string { return "Codex" }
func (codexHarness) Detect(ctx context.Context) (registry.HarnessDetection, error) {
	// Stub: real detection (version, rate_limits.plan_type) lands later.
	return registry.HarnessDetection{}, nil
}

// ---------------------------------------------------------------------------
// Default registries
// ---------------------------------------------------------------------------

// DefaultHarnesses returns a registry pre-populated with the Claude and Codex
// harness providers.
func DefaultHarnesses() *registry.HarnessRegistry {
	r := registry.NewHarnessRegistry()
	mustRegisterHarness(r, claudeHarness{})
	mustRegisterHarness(r, codexHarness{})
	return r
}

// DefaultDataProviderID is the provider selected when none is configured.
const DefaultDataProviderID = "native"

// DefaultData returns a registry pre-populated with the native (default) and
// ccusage (optional) data providers. Native parses ~/.claude and ~/.codex with
// the stdlib and is always available; ccusage is a graceful no-op when the
// external tool is absent.
func DefaultData() *registry.DataRegistry {
	r := registry.NewDataRegistry()
	mustRegisterData(r, data.NewNativeProvider())
	mustRegisterData(r, data.NewCcusageProvider())
	return r
}

// SelectData resolves the provider to use from r. It returns the provider
// registered under id when it exists AND reports available; otherwise it falls
// back to the native provider so the tool always has a working source. The
// returned id is the provider actually chosen (which may differ from the
// request when a configured provider is unavailable).
func SelectData(ctx context.Context, r *registry.DataRegistry, id string) (registry.DataProvider, string) {
	if id == "" {
		id = DefaultDataProviderID
	}
	if p, ok := r.Get(id); ok && p.Available(ctx) {
		return p, id
	}
	if p, ok := r.Get(DefaultDataProviderID); ok {
		return p, DefaultDataProviderID
	}
	return data.NewNativeProvider(), DefaultDataProviderID
}

func mustRegisterHarness(r *registry.HarnessRegistry, p registry.HarnessProvider) {
	if err := r.Register(p); err != nil {
		panic(err)
	}
}

func mustRegisterData(r *registry.DataRegistry, p registry.DataProvider) {
	if err := r.Register(p); err != nil {
		panic(err)
	}
}
