package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
	"time"
)

// spaCSP is the strict Content-Security-Policy the spine serves with the SPA
// (VAL-SPA-017): scripts only from 'self' — no eval, no inline, no CDN — which
// the compiled, fully self-contained bundle (vendored preact) runs clean under.
// connect-src 'self' covers the API + the SSE stream; styles are a real
// stylesheet, so no 'unsafe-inline' anywhere.
const spaCSP = "default-src 'none'; script-src 'self'; style-src 'self'; " +
	"connect-src 'self'; img-src 'self' data:; font-src 'self'; " +
	"base-uri 'none'; frame-ancestors 'none'; form-action 'self'"

// spaHandler serves an embedded SPA mounted at urlPrefix ("" for the v1 app at /,
// "/v2" for the FRONTEND V2 app):
//   - strict CSP + nosniff on every response,
//   - <prefix>/dist/* content-hashed assets are cache-forever (immutable),
//   - index.html is no-cache (it names the current bundle),
//   - any path that is not an embedded file falls back to index.html so
//     history-API deep links (/audit, /v2/spend) load the app shell.
func spaHandler(spa fs.FS, urlPrefix string) (http.Handler, error) {
	index, err := fs.ReadFile(spa, "index.html")
	if err != nil {
		return nil, err
	}
	// A strong ETag over the shell so the no-cache index.html revalidates cheaply:
	// a warm client sends If-None-Match and gets a bodiless 304 (embed.FS carries a
	// zero ModTime, so Last-Modified can't drive revalidation — the ETag does).
	sum := sha256.Sum256(index)
	indexETag := fmt.Sprintf("%q", hex.EncodeToString(sum[:16]))

	// StripPrefix so the file server resolves <prefix>/dist/x against the FS root
	// (dist/x). With an empty prefix it is a passthrough — v1 behavior is unchanged.
	fileServer := http.StripPrefix(urlPrefix, http.FileServer(http.FS(spa)))
	serveIndex := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", indexETag)
		// http.ServeContent honors If-None-Match against the ETag header → 304.
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", spaCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")

		rel := strings.TrimPrefix(r.URL.Path, urlPrefix)
		p := strings.TrimPrefix(rel, "/")
		// The shell (mount root and index.html) goes through the ETag-aware path so
		// it supports 304 revalidation; content-hashed dist/* assets stay immutable.
		if p == "" || p == "index.html" {
			serveIndex(w, r)
			return
		}
		if info, err := fs.Stat(spa, p); err == nil && !info.IsDir() {
			if strings.HasPrefix(rel, "/dist/") {
				// Content-hashed bundle: immutable, cache forever.
				h.Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				h.Set("Cache-Control", "no-cache")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		// History-API fallback: serve the app shell for client-side routes.
		serveIndex(w, r)
	}), nil
}
