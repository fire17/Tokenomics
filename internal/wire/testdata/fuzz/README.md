# Wire fuzz corpus — phase-slotted

Go's file-based fuzz seed corpus for the `internal/wire` transport leaf. Each
`FuzzXxx/` directory holds committed seed inputs (`go test fuzz v1` format) that
`go test -fuzz` replays and grows.

Phases (RES-1 wire path, spine-owned):

- **`FuzzWire/`** — the *wire* phase. Live and enforced by `FuzzWire`
  (`internal/wire/fuzz_test.go`): the envelope/message/DesiredState decoders never
  panic and are allocation-bounded on arbitrary bytes; an unknown `Kind` /
  `schema_version` decodes to log+ack rather than crashing (VAL-FUZZ-010 /
  VAL-WIRE-004/005). Seeds here supplement the in-source `f.Add` seeds.
- **`agent/`** — the *agent* phase seam (agent inbox/outbox framing fuzzers).
  Pre-slotted, not yet populated — lands when the agent-side proto fuzzers ship.
- **`server/`** — the *server* phase seam (spine `/v1/*` request/SSE framing
  fuzzers). Pre-slotted, not yet populated — lands with the spine-server track
  (W-SRV-PROTO).

The `agent/` and `server/` dirs are phase placeholders: no fuzz function reads
them yet, so they carry only a `.gitkeep`. Do not put non-corpus files inside a
`FuzzXxx/` directory — Go parses every file there as a seed input.
