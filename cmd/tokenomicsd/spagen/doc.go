// Package spagen generates the SPA's typed API surface (web/src/api.gen.ts)
// DIRECTLY from the committed OpenAPI snapshot (cmd/tokenomicsd/openapi.snapshot.json),
// closing VAL-SPA-006: the generator PARSES the OpenAPI document and derives its
// output from it — the operation registry is walked from `paths`, and each
// interface from `components.schemas` (a real JSON-Schema → TypeScript walk).
// Nothing is a hardcoded literal of the shapes.
//
// The hand-authored response DTOs the live /v1 handlers return (Session,
// DevState, FleetPage, …) are NOT described as OpenAPI component schemas, so they
// live in the hand-maintained web/src/api.dtos.ts and are re-exported from
// api.gen.ts — importers keep a single `./api.gen.js` entry point, and the
// generated file contains only genuinely-derived content plus that one re-export.
//
// Both the `go generate` driver (cmd/tokenomicsd/apigen.go) and the golden
// byte-diff test import this package, so the checked-in api.gen.ts is provably
// `GenerateAPITypes(parse(openapi.snapshot.json))`.
package spagen
