package server

import (
	"net/http"
	"strconv"
)

// Shared cursor+limit pagination for the admin list surfaces (revamp B2). It
// mirrors the /v1/inbox pull convention: an opaque cursor in, a next_cursor out,
// and a capped limit. The cursor is an offset into the handler's already-sorted
// slice encoded as a decimal string — opaque to clients, forward-tolerant on the
// server (a malformed/absent cursor starts at the beginning; unknown params are
// ignored per the forward-tolerance invariant). A response carries next_cursor
// "" exactly when the slice is exhausted.
const (
	defaultPageLimit = 100
	maxPageLimit     = 500
)

// pageParams reads the shared ?cursor= + ?limit= query params. limit clamps to
// [1, maxPageLimit] defaulting to defaultPageLimit; a bad/negative cursor is
// treated as offset 0 (forward-tolerant — never a 4xx, matching /v1/inbox which
// only rejects an outright non-integer since-cursor).
func pageParams(r *http.Request) (offset, limit int) {
	limit = defaultPageLimit
	if q := r.URL.Query().Get("limit"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > maxPageLimit {
		limit = maxPageLimit
	}
	if q := r.URL.Query().Get("cursor"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			offset = n
		}
	}
	return offset, limit
}

// pageSlice returns items[offset:offset+limit] and the next cursor ("" when the
// page reaches the end). An offset past the end yields an empty (non-nil) page
// and no cursor. Callers still nil-guard the returned page for a stable wire
// shape (a nil input slice slices to nil).
func pageSlice[T any](items []T, offset, limit int) (page []T, next string) {
	if offset >= len(items) {
		return []T{}, ""
	}
	end := offset + limit
	if end >= len(items) {
		return items[offset:], ""
	}
	return items[offset:end], strconv.Itoa(end)
}
