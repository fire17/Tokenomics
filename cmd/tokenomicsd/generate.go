//go:generate go run ./web.go
//go:generate go run ./web2.go
//go:generate go run ./apigen.go

package main

// This file is a go:generate driver that builds the SPA.
// web.go:  builds the v1 admin SPA (web/src → spa/dist, served at /)
// web2.go: builds the FRONTEND V2 app (web2/src → spa2/dist, served at /v2/)
// apigen.go: generates TypeScript API client types from openapi.json
