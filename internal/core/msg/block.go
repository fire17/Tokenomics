package msg

// BlockFilter is the RES-FRIEND filter-at-ingest hook (DESIGN §4 residual-risk
// #1, INTERFACES §5): an injected predicate that reports whether an inbound
// message is from a blocked peer. When it returns true, Ingest still STORES
// the record (log+ack discipline, audit/forward-compat — VAL-BLOCK-002) but
// never advances Unread or the Badge for it (VAL-BLOCK-001), so a blocked
// peer can never nudge the local badge even when a message slips past spine's
// server-side block-drop-at-ingress.
//
// The block knowledge lives ENTIRELY in the injected predicate — supplied at
// wiring time by T5-social's local block mirror. core/msg holds no block,
// relation, or identity state and imports no social/identity package
// (VAL-BLOCK-003): absent a filter the default is allow-all (every inbound
// counts), keeping the store identity/relation-free.
type BlockFilter func(m Message) bool

// SetBlockFilter installs (or clears, with nil) the block filter-at-ingest
// predicate. Wiring-time only by convention (main.go/DI layer, before sync
// starts), but guarded by the store lock so a late swap is race-safe.
func (s *Store) SetBlockFilter(f BlockFilter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.blockFilter = f
}
