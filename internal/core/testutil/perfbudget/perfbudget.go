package perfbudget

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// BudgetKind fixes the comparison direction of Check.
type BudgetKind int

const (
	// LatencyCap asserts the observed duration is <= the budget (a ceiling).
	LatencyCap BudgetKind = iota
	// RSSCap asserts the observed byte count is <= the budget (a ceiling).
	RSSCap
	// ThroughputFloor asserts the observed bytes/sec is >= the budget (a floor).
	ThroughputFloor
)

func (k BudgetKind) String() string {
	switch k {
	case LatencyCap:
		return "LatencyCap"
	case RSSCap:
		return "RSSCap"
	case ThroughputFloor:
		return "ThroughputFloor"
	default:
		return "Unknown"
	}
}

// Tolerance is the allowed regression slack: a measurement may be up to 10%
// WORSE than its budget before the gate turns red (VAL-TEST-009).
const Tolerance = 0.10

// Budget is one perf target. Exactly one of Max/Bytes is meaningful per Kind:
// LatencyCap uses Max; RSSCap and ThroughputFloor use Bytes (a byte cap, or a
// bytes/sec floor, respectively).
type Budget struct {
	Name  string        `json:"name"`
	Kind  BudgetKind    `json:"kind"`
	Max   time.Duration `json:"max_ns,omitempty"` // nanoseconds; used iff Kind==LatencyCap
	Bytes int64         `json:"bytes,omitempty"`  // RSS cap OR throughput floor (B/s)
	Phase int           `json:"phase"`            // 1 = measured now, 3 = skip stub
	Note  string        `json:"note,omitempty"`
}

// Registry is the ordered set of budgets loaded from bench-budgets.json.
type Registry struct {
	Budgets []Budget `json:"budgets"`
}

// Load reads the budget registry from path.
func Load(path string) (*Registry, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("perfbudget: read %s: %w", path, err)
	}
	var r Registry
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("perfbudget: parse %s: %w", path, err)
	}
	if len(r.Budgets) == 0 {
		return nil, fmt.Errorf("perfbudget: no budgets in %s", path)
	}
	return &r, nil
}

// Phase1 returns the budgets measured in this phase.
func (r *Registry) Phase1() []Budget {
	var out []Budget
	for _, b := range r.Budgets {
		if b.Phase == 1 {
			out = append(out, b)
		}
	}
	return out
}

// Phase3 returns the skip-stub (not-yet-built) budgets.
func (r *Registry) Phase3() []Budget {
	var out []Budget
	for _, b := range r.Budgets {
		if b.Phase == 3 {
			out = append(out, b)
		}
	}
	return out
}

// Get returns the budget with the given name.
func (r *Registry) Get(name string) (Budget, bool) {
	for _, b := range r.Budgets {
		if b.Name == name {
			return b, true
		}
	}
	return Budget{}, false
}

// Observation is a measured value for a latency/RSS budget (dur for LatencyCap,
// bytes for RSSCap) or a throughput budget (bytesPerSec for ThroughputFloor).
type Observation struct {
	Dur         time.Duration
	Bytes       int64
	BytesPerSec float64
}

// Check evaluates obs against b, applying the Tolerance in the WORSE direction
// per Kind. It returns nil when within budget, else a descriptive error.
func Check(b Budget, obs Observation) error {
	switch b.Kind {
	case LatencyCap:
		limit := time.Duration(float64(b.Max) * (1 + Tolerance))
		if obs.Dur > limit {
			return fmt.Errorf("%s: %s > cap %s +%.0f%% (%s)", b.Name, obs.Dur, b.Max, Tolerance*100, limit)
		}
	case RSSCap:
		limit := int64(float64(b.Bytes) * (1 + Tolerance))
		if obs.Bytes > limit {
			return fmt.Errorf("%s: %d bytes > cap %d +%.0f%% (%d)", b.Name, obs.Bytes, b.Bytes, Tolerance*100, limit)
		}
	case ThroughputFloor:
		limit := float64(b.Bytes) * (1 - Tolerance)
		if obs.BytesPerSec < limit {
			return fmt.Errorf("%s: %.0f B/s < floor %d -%.0f%% (%.0f)", b.Name, obs.BytesPerSec, b.Bytes, Tolerance*100, limit)
		}
	default:
		return fmt.Errorf("%s: unknown budget kind %d", b.Name, b.Kind)
	}
	return nil
}
