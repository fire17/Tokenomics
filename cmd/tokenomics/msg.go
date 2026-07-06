// The headless `tokenomics msg` subcommand (T4.5, VAL-MSG-020,
// VAL-SUGGEST-005): the enterprise-backbone view of the local messaging
// store. Like the other headless commands it never prompts, never launches
// the TUI, prints no secret values, and is safe under a pipe.
//
//	tokenomics msg inbox [--json] [--store NAME]
//	    → threads (UpdatedAt-desc), the unread badge, and the P17 health
//	      block (msg_enqueue_total, msg_ingest_total, msg_dedupe_hit_total,
//	      msg_unknown_kind_total, msg_compaction_total, msg_queue_depth,
//	      msg_unread_total, msg_sync_age_s) — all sampled lazily at this
//	      call, off any TUI render path.
//	tokenomics msg suggest --rec ID [--json] [--store NAME]
//	    → wrap the locally-authored recommendation ID (authored-recs.json)
//	      into a kind:suggestion outbox message for org review and print it.
//	      Emit-only: accept/reject is the spine POST
//	      /v1/suggestions/{id}/accept|reject route invoked by the admin SPA
//	      (RES-19), never a local write.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/usercatalog"
)

// msgUsage prints the msg subcommand roster to stderr.
func msgUsage(stderr *os.File) {
	fmt.Fprintf(stderr, "tokenomics msg — local messaging store (headless)\n\nusage:\n  tokenomics msg inbox [--json] [--store NAME]\n  tokenomics msg send --thread ID --kind chat|feedback ... [--store NAME]\n  tokenomics msg read --thread ID [--upto SEQ] [--store NAME]\n  tokenomics msg consent status|grant|revoke [--store NAME]\n  tokenomics msg suggest --rec ID [--json] [--store NAME]\n  tokenomics msg share <rec-id> --to DEV [--note ...] [--store NAME]\n  tokenomics msg share --config --to DEV [--note ...] [--store NAME]\n  tokenomics msg import <share-id> [--all | --only ids | --skip ids] [--rename old=new] [--with-profile] [--store NAME]\n  tokenomics msg chat <friend> --text \"...\" [--from DEV] [--store NAME]\n  tokenomics msg friends <action> <peer> [--from DEV] [--store NAME]\n")
}

// runMsg routes the msg subcommands.
func runMsg(args []string, stdout, stderr *os.File) int {
	if len(args) == 0 {
		msgUsage(stderr)
		return 2
	}
	switch args[0] {
	case "inbox":
		return runMsgInbox(args[1:], stdout, stderr)
	case "send":
		return runMsgSend(args[1:], stdout, stderr)
	case "read":
		return runMsgRead(args[1:], stdout, stderr)
	case "consent":
		return runMsgConsent(args[1:], stdout, stderr)
	case "suggest":
		return runMsgSuggest(args[1:], stdout, stderr)
	case "share":
		return runMsgShare(args[1:], stdout, stderr)
	case "import":
		return runMsgImport(args[1:], stdout, stderr)
	case "chat":
		return runMsgChat(args[1:], stdout, stderr)
	case "friends":
		return runMsgFriends(args[1:], stdout, stderr)
	default:
		msgUsage(stderr)
		fmt.Fprintf(stderr, "\ntokenomics msg: unknown subcommand %q\n", args[0])
		return 2
	}
}

// msgInboxPayload is the `msg inbox --json` shape: schema-versioned threads +
// badge + the observability health block (VAL-MSG-020).
type msgInboxPayload struct {
	SchemaVersion string           `json:"schema_version"`
	Threads       []msg.ThreadMeta `json:"threads"`
	Badge         msg.Badge        `json:"badge"`
	Health        msg.Health       `json:"health"`
}

// runMsgInbox implements `tokenomics msg inbox --json`.
func runMsgInbox(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics msg inbox", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		asJSON    bool
		storeName string
	)
	fs.BoolVar(&asJSON, "json", true, "emit threads+badge+health as JSON (default; the only format)")
	fs.StringVar(&storeName, "store", msg.StoreName, "config-relative NDJSON store name (tests/tooling)")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `tokenomics msg inbox — thread list, unread badge, health block (headless)

usage:
  tokenomics msg inbox [--json] [--store NAME]

Reads the local message store (%s under the tool config dir) and emits
threads (most recently updated first), the unread badge, and the messaging
health counters/gauges. msg_sync_age_s is -1 until a first sync. Exit 0 on
success, 1 on a store error, 2 on a usage error.
`, msg.StoreName)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	_ = asJSON // inbox is inherently headless; JSON is the only format.

	store, err := msg.OpenStore(storeName)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	threads, err := store.Threads()
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	badge, err := store.Unread()
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	payload := msgInboxPayload{
		SchemaVersion: msg.CurrentSchemaVersion,
		Threads:       threads,
		Badge:         badge,
		// Sampled lazily HERE, on explicit demand — never precomputed in a
		// render path (P17, VAL-MSG-020).
		Health: store.Health(),
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, string(data))
	return 0
}

// msgSuggestPayload is the `msg suggest --json` shape: the enqueued
// kind:suggestion outbox record (Seq 0, awaiting sync), carrying the authored
// registry.Recommendation verbatim — in the message body's SealedBody.Rec and
// the top-level rec v1 projection; no third rec schema (RES-17).
type msgSuggestPayload struct {
	SchemaVersion string      `json:"schema_version"`
	Suggested     msg.Message `json:"suggested"`
	QueueDepth    int         `json:"queue_depth"`
}

// runMsgSuggest implements `tokenomics msg suggest --rec ID` (VAL-SUGGEST-005):
// load the dev's locally-authored recommendation, wrap it via msg.Suggestion
// (kind:suggestion, thread suggestion:<slug> — RES-19), enqueue it for the org
// sync, and print the outbox record as JSON. Non-interactive by construction:
// exit 0 on success, 1 on a store/lookup error, 2 on a usage error. Emit-only
// (VAL-SUGGEST-004): acceptance is the spine/SPA's route, never a local write.
func runMsgSuggest(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics msg suggest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		recID     string
		asJSON    bool
		storeName string
	)
	fs.StringVar(&recID, "rec", "", "id of the locally-authored recommendation to suggest (required)")
	fs.BoolVar(&asJSON, "json", true, "emit the enqueued suggestion as JSON (default; the only format)")
	fs.StringVar(&storeName, "store", msg.StoreName, "config-relative NDJSON store name (tests/tooling)")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `tokenomics msg suggest — submit a locally-authored rec for org review (headless)

usage:
  tokenomics msg suggest --rec ID [--json] [--store NAME]

Loads the authored recommendation ID from %s, wraps it VERBATIM into a
kind:suggestion message on the thread "suggestion:<slug>" and enqueues it in
the local outbox for the next org sync. Prints the enqueued record as JSON.
Emit-only: review/accept happens org-side (admin SPA). Exit 0 on success,
1 on a store or lookup error, 2 on a usage error.
`, usercatalog.FileName)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if recID == "" {
		fs.Usage()
		fmt.Fprintf(stderr, "\ntokenomics msg suggest: --rec ID is required\n")
		return 2
	}
	_ = asJSON // suggest is inherently headless; JSON is the only format.

	uc, err := usercatalog.Load()
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	var m msg.Message
	found := false
	for i := range uc.Recommendations {
		if uc.Recommendations[i].ID == recID {
			m, err = msg.Suggestion(uc.Recommendations[i], "")
			if err != nil {
				fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
				return 1
			}
			found = true
			break
		}
	}
	if !found {
		fmt.Fprintf(stderr, "tokenomics msg: no authored recommendation %q in %s (author it first: TUI recs menu → \"Author a rec\")\n", recID, usercatalog.FileName)
		return 1
	}

	store, err := msg.OpenStore(storeName)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	uuid, err := store.Enqueue(m)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	// Echo the record AS ENQUEUED (At stamped, Seq 0 unsent sentinel) from the
	// store, so the transcript shows exactly what the sync will carry.
	payload := msgSuggestPayload{SchemaVersion: msg.CurrentSchemaVersion}
	for _, om := range store.Outbox() {
		payload.QueueDepth++
		if om.ClientUUID == uuid {
			payload.Suggested = *om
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
