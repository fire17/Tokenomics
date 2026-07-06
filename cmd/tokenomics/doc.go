// Command tokenomics is the single static-binary entrypoint. It assembles the
// core snapshot and renders it through one of two frontends that consume the
// same value (VAL-ARCH-002/003): the Charm TUI (default) or headless JSON
// (--json). It owns flag parsing only; all economics live in the core engine.
package main
