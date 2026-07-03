//go:generate go run ./web.go
//go:generate go run ./apigen.go

package main

// This file is a go:generate driver that builds the SPA.
// web.go: builds TypeScript/TSX with esbuild
// apigen.go: generates TypeScript API client types from openapi.json
