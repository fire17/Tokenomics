package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/safeio"
)

// runConfig is the headless economics-config control surface (Goal 3b: full CLI
// getters/setters so agents drive the tokenomics system without launching the TUI):
//
//	tokenomics config [list]           — print the effective economics table as JSON
//	tokenomics config path             — print the config file path
//	tokenomics config keys             — list every settable key
//	tokenomics config get <key>        — print one value
//	tokenomics config set <key> <val>  — set a value and persist it (atomic, 0600)
//
// Keys: tokenizer_ratio, credits_per_usd, compaction_savings_fraction,
// plan_util_target, and the map entries plans.<name> / rating_weights.<name> /
// rating_thresholds.<name>. cfgScalars + mapField are the single EXTENSION POINT —
// add a key there as new settings land (standing "keep extending" directive).
func runConfig(args []string, stdout, stderr *os.File) int {
	sub := "list"
	if len(args) > 0 {
		sub = args[0]
	}
	cfg, _, err := config.LoadOrDefault(config.UserConfigPath())
	if err != nil {
		fmt.Fprintf(stderr, "config: load: %v\n", err)
		return 1
	}

	switch sub {
	case "list", "dump":
		b, err := json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "config: marshal: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(b))
		return 0
	case "path":
		fmt.Fprintln(stdout, config.UserConfigPath())
		return 0
	case "keys":
		for _, k := range configKeys(cfg) {
			fmt.Fprintln(stdout, k)
		}
		return 0
	case "get":
		if len(args) < 2 {
			fmt.Fprintln(stderr, "usage: tokenomics config get <key>")
			return 2
		}
		v, ok := configGet(cfg, args[1])
		if !ok {
			fmt.Fprintf(stderr, "config: unknown key %q (see `tokenomics config keys`)\n", args[1])
			return 2
		}
		fmt.Fprintln(stdout, v)
		return 0
	case "set":
		if len(args) < 3 {
			fmt.Fprintln(stderr, "usage: tokenomics config set <key> <value>")
			return 2
		}
		if err := configSet(&cfg, args[1], args[2]); err != nil {
			fmt.Fprintf(stderr, "config: %v\n", err)
			return 2
		}
		data, err := json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "config: marshal: %v\n", err)
			return 1
		}
		// Round-trip guard: never persist something Parse would later reject.
		if _, err := config.Parse(data); err != nil {
			fmt.Fprintf(stderr, "config: refusing to write an invalid config: %v\n", err)
			return 1
		}
		if _, err := safeio.WriteConfigFileAtomic("economics.json", data, 0o600); err != nil {
			fmt.Fprintf(stderr, "config: write: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "set %s = %s\n", args[1], args[2])
		return 0
	default:
		fmt.Fprintf(stderr, "unknown config subcommand %q (list|get|set|keys|path)\n", sub)
		return 2
	}
}

type cfgScalar struct {
	get func(config.Config) float64
	set func(*config.Config, float64)
}

// cfgScalars is the registry of top-level scalar economics knobs (the extension
// point: add a line here when a new scalar setting lands).
var cfgScalars = map[string]cfgScalar{
	"tokenizer_ratio":             {func(c config.Config) float64 { return c.TokenizerRatio }, func(c *config.Config, v float64) { c.TokenizerRatio = v }},
	"credits_per_usd":             {func(c config.Config) float64 { return c.CreditsPerUSD }, func(c *config.Config, v float64) { c.CreditsPerUSD = v }},
	"compaction_savings_fraction": {func(c config.Config) float64 { return c.CompactionSavingsFraction }, func(c *config.Config, v float64) { c.CompactionSavingsFraction = v }},
	"plan_util_target":            {func(c config.Config) float64 { return c.PlanUtilTarget }, func(c *config.Config, v float64) { c.PlanUtilTarget = v }},
}

// mapField resolves a dotted key (plans.<name> / rating_weights.<name> /
// rating_thresholds.<name>) to the backing map + entry name, creating the map if
// needed. ok=false for a non-map key.
func mapField(c *config.Config, key string) (m map[string]float64, name string, ok bool) {
	switch {
	case strings.HasPrefix(key, "plans."):
		if c.Plans == nil {
			c.Plans = map[string]float64{}
		}
		return c.Plans, strings.TrimPrefix(key, "plans."), true
	case strings.HasPrefix(key, "rating_weights."):
		if c.RatingWeights == nil {
			c.RatingWeights = map[string]float64{}
		}
		return c.RatingWeights, strings.TrimPrefix(key, "rating_weights."), true
	case strings.HasPrefix(key, "rating_thresholds."):
		if c.RatingThresholds == nil {
			c.RatingThresholds = map[string]float64{}
		}
		return c.RatingThresholds, strings.TrimPrefix(key, "rating_thresholds."), true
	}
	return nil, "", false
}

func configGet(c config.Config, key string) (string, bool) {
	if key == "schema_version" {
		return c.SchemaVersion, true
	}
	if s, ok := cfgScalars[key]; ok {
		return strconv.FormatFloat(s.get(c), 'g', -1, 64), true
	}
	if m, name, ok := mapField(&c, key); ok {
		if v, ok := m[name]; ok {
			return strconv.FormatFloat(v, 'g', -1, 64), true
		}
	}
	return "", false
}

func configSet(c *config.Config, key, value string) error {
	if s, ok := cfgScalars[key]; ok {
		f, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return fmt.Errorf("set %s: %q is not a number", key, value)
		}
		s.set(c, f)
		return nil
	}
	if m, name, ok := mapField(c, key); ok {
		if name == "" {
			return fmt.Errorf("set %s: missing entry name after the prefix", key)
		}
		f, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return fmt.Errorf("set %s: %q is not a number", key, value)
		}
		m[name] = f
		return nil
	}
	return fmt.Errorf("unknown or read-only key %q (see `tokenomics config keys`)", key)
}

// configKeys lists every settable key: the fixed scalars plus the live map entries.
func configKeys(c config.Config) []string {
	keys := []string{"tokenizer_ratio", "credits_per_usd", "compaction_savings_fraction", "plan_util_target"}
	for k := range c.Plans {
		keys = append(keys, "plans."+k)
	}
	for k := range c.RatingWeights {
		keys = append(keys, "rating_weights."+k)
	}
	for k := range c.RatingThresholds {
		keys = append(keys, "rating_thresholds."+k)
	}
	sort.Strings(keys)
	return keys
}
