// The peer rec-sharing half of the headless `tokenomics msg` verb (T5,
// VAL-SHARE-001..005/008): non-interactive `msg share` of a single authored
// recommendation OR the whole authored catalog to a friend, enqueued to the
// local outbox. Like every headless command: JSON on stdout, exit 0 on success
// / 1 on a store or pack error / 2 on a usage error, never a prompt, never a
// TUI launch, never a secret value.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/social"
	"tokenomics/internal/core/usercatalog"
	"tokenomics/internal/enroll"
)

// msgSharePayload is the `msg share --json` shape: the record AS ENQUEUED (Seq 0
// unsent sentinel, At stamped, ClientUUID assigned) plus the outbox depth —
// exactly what the next sync tick will carry to the peer thread.
type msgSharePayload struct {
	SchemaVersion string      `json:"schema_version"`
	Shared        msg.Message `json:"shared"`
	QueueDepth    int         `json:"queue_depth"`
}

// runMsgShare implements `tokenomics msg share` (VAL-SHARE-001..005/008):
//
//	tokenomics msg share <rec-id> --to <friend>   — share one authored rec
//	tokenomics msg share --config --to <friend>   — share the whole catalog
//
// A single rec fills SealedBody.Rec AND the top-level Message.Rec v1 projection
// (so T4's Validate cheap-gate + the server-visible projection both fire); a
// config share fills SealedBody.Recs verbatim (no third schema, RES-17). Every
// rec runs NormalizeAuthored+Validate at SEND as the cheap-gate — an invalid rec
// refuses-send with exit 1 BEFORE any outbound (VAL-SHARE-004); an over-256KB
// config share refuses-send too (VAL-SHARE-005). The friend edge is
// server-authoritative — this offline path enqueues to the peer:<a>+<b> thread
// and spine re-checks friendship at ingress (VAL-SOC-003). --with-profile is
// GATED until the recipient import-apply pipeline ships: it returns exit 2
// "profile-share not yet available" while rec-only ships unchanged
// (VAL-SHARE-008). From is stamped HERE (the DI layer): the enrolled identity
// when present, else --from (core never derives self).
func runMsgShare(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics msg share", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		to          string
		config      bool
		withProfile bool
		note        string
		from        string
		stateDir    string
		asJSON      bool
		storeName   string
	)
	fs.StringVar(&to, "to", "", "peer dev id to share with (required)")
	fs.BoolVar(&config, "config", false, "share the whole authored catalog instead of a single rec")
	fs.BoolVar(&withProfile, "with-profile", false, "also share whitelisted profile choices (not yet available)")
	fs.StringVar(&note, "note", "", "optional free-text note to accompany the share")
	fs.StringVar(&from, "from", "", "dev id stamped as From (dev-auth stand-in; the enrolled identity wins when present)")
	fs.StringVar(&stateDir, "state", "", "enrolled agent state dir for the From identity (optional)")
	fs.BoolVar(&asJSON, "json", true, "emit the enqueued share as JSON (default; the only format)")
	fs.StringVar(&storeName, "store", msg.StoreName, "config-relative NDJSON store name (tests/tooling)")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `tokenomics msg share — share an authored rec (or the whole catalog) with a friend (headless)

usage:
  tokenomics msg share <rec-id> --to DEV [--note "..."] [--from DEV]
  tokenomics msg share --config --to DEV [--note "..."] [--from DEV]

Loads the authored recommendation(s) from %s and enqueues a kind:"share"
message on the peer thread "peer:<a>+<b>" in the local outbox; the next sync
delivers it (the server re-checks friendship at ingress). A single rec rides
SealedBody.Rec + the top-level rec projection; --config rides SealedBody.Recs
verbatim. Each rec is validated at send; an invalid or over-cap share refuses.
--with-profile is not yet available (exit 2). Exit 0 on success, 1 on a store
or pack error, 2 on a usage error.
`, usercatalog.FileName)
	}
	// Parse tolerating a leading <rec-id> positional interleaved with flags
	// (the contract form is `msg share <rec-id> --to DEV`; Go's flag package
	// stops at the first non-flag, so re-parse the tail after each positional).
	var rest []string
	rem := args
	for len(rem) > 0 {
		if err := fs.Parse(rem); err != nil {
			return 2
		}
		rem = fs.Args()
		if len(rem) == 0 {
			break
		}
		rest = append(rest, rem[0])
		rem = rem[1:]
	}
	_ = asJSON // share is inherently headless; JSON is the only format.

	if to == "" {
		fs.Usage()
		fmt.Fprintf(stderr, "\ntokenomics msg share: --to DEV is required\n")
		return 2
	}

	// --with-profile is gated until the recipient import-apply pipeline lands:
	// refuse a half-carrier rather than ship profile data no client can import
	// (VAL-SHARE-008). Checked BEFORE any load/send so nothing is emitted.
	if withProfile {
		fmt.Fprintf(stderr, "tokenomics msg share: profile-share not yet available (rec-only share ships; retry without --with-profile)\n")
		return 2
	}

	// Self resolution (the DI-layer identity): enrolled identity first, --from
	// else. A share needs a distinct self for the peer thread.
	self := from
	if id, ierr := enroll.Load(stateDir); ierr == nil && id.DevID != "" {
		self = id.DevID
	}
	if self == "" {
		fs.Usage()
		fmt.Fprintf(stderr, "\ntokenomics msg share: a self dev id is required (enroll first, or pass --from DEV)\n")
		return 2
	}

	// Gather the rec(s) to share.
	uc, err := usercatalog.Load()
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	recs := uc.Recommendations
	if !config {
		if len(rest) != 1 {
			fs.Usage()
			fmt.Fprintf(stderr, "\ntokenomics msg share: give exactly one <rec-id> (or use --config for the whole catalog)\n")
			return 2
		}
		idx := -1
		for i := range uc.Recommendations {
			if uc.Recommendations[i].ID == rest[0] {
				idx = i
				break
			}
		}
		if idx < 0 {
			fmt.Fprintf(stderr, "tokenomics msg share: no authored recommendation %q in %s (author it first: TUI recs menu → \"Author a rec\")\n", rest[0], usercatalog.FileName)
			return 1
		}
		recs = uc.Recommendations[idx : idx+1]
	} else if len(rest) != 0 {
		fs.Usage()
		fmt.Fprintf(stderr, "\ntokenomics msg share: --config takes no positional rec-id\n")
		return 2
	}
	if len(recs) == 0 {
		fmt.Fprintf(stderr, "tokenomics msg share: no authored recommendations in %s (author one first)\n", usercatalog.FileName)
		return 1
	}

	// Pack via social's substrate-free packer: validates each rec (cheap-gate)
	// and enforces the 256 KB body cap. A pack error refuses BEFORE store.Send,
	// so an invalid/over-cap share emits nothing (VAL-SHARE-004/005).
	m, err := social.PackShareFor(self, to, recs, note, false, nil)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg share: %v\n", err)
		return 1
	}
	m.From = self

	store, err := msg.OpenStore(storeName)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	uuid, err := store.Send(m)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}

	// Echo the record AS ENQUEUED (At stamped, Seq 0 unsent sentinel, ClientUUID
	// assigned — the per-share BundleID, VAL-SHARE-003) from the store.
	payload := msgSharePayload{SchemaVersion: msg.CurrentSchemaVersion}
	for _, om := range store.Outbox() {
		payload.QueueDepth++
		if om.ClientUUID == uuid {
			payload.Shared = *om
		}
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, string(data))
	return 0
}
