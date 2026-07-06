// Package policy implements the enterprise tool-policy surface (VAL-HEADLESS-002).
//
// An admin declares a DESIRED tool policy — which recommendations developers
// should have — in a YAML file named tokenomic_choices.yml. The headless
// service reads it, compares each declared tool against what the machine
// actually has (the snapshot's detection-driven catalog presence), and emits a
// structured "central report" payload suitable for a central collector.
//
// SCOPE (AGENTS.md hard rule #3, VAL-HEADLESS-002): this is REPORTING ONLY.
// No install, no enforcement, and no real upload happen here. The central
// report carries an Upload stub whose status is "deferred" and documents that
// enforcement/install and real upload are a later phase. Keeping the interfaces
// clean for that phase is the point of this package.
//
// This is a core engine package (VAL-ARCH-001): it imports only the standard
// library, the leaf snapshot contract, and the YAML parser — never a
// presentation/TUI package. It prints no secret values (AGENTS.md hard rule #6):
// only tool ids, presence booleans, host facts already in the snapshot, and
// headline economics — never a credential, key, token, or account identifier.
package policy
