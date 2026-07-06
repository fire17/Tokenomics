// Package config holds the editable, effective-dated economics configuration
// (per-model prices, modifiers, plan costs, rating weights/thresholds,
// tokenizer ratio, provenance + access date) and the date-aware cost logic
// that reads it.
//
// Per AGENTS.md hard rule #5, no pricing magic numbers live in computation
// code: cost/rating logic reads this table. Defaults are embedded at build
// time from economics.json; an operator may override them with an editable
// file at the path returned by UserConfigPath (e.g. ~/.config/tokenomics/
// economics.json) loaded by LoadOrDefault.
//
// This is a core engine package (VAL-ARCH-001): it imports only the standard
// library and never a presentation/TUI package.
package config
