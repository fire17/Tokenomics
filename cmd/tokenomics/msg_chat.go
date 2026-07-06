// The chat half of the headless `tokenomics msg` verb (W-MSG-CHAT,
// VAL-CHAT-018): non-interactive send / read / consent against the local
// message store. Like every headless command: JSON on stdout, exit 0 on
// success / 1 on a store or consent error / 2 on a usage error, never a
// prompt, never a TUI launch, never a secret value.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/enroll"
)

// msgSendPayload is the `msg send --json` shape: the record AS ENQUEUED (Seq 0
// unsent sentinel, At stamped) plus the outbox depth — exactly what the next
// sync tick will carry.
type msgSendPayload struct {
	SchemaVersion string      `json:"schema_version"`
	Sent          msg.Message `json:"sent"`
	QueueDepth    int         `json:"queue_depth"`
}

// runMsgSend implements `tokenomics msg send` (VAL-CHAT-018): enqueue a
// consent-gated dev→admin (or peer) message to the local outbox — offline-safe
// by construction (CHAT-001: the NDJSON append happens before any network I/O;
// sync delivers it later). kind chat carries --text; kind feedback carries
// --rating/--experience and an optional --rec-scope (general when empty,
// CHAT-002). From is stamped HERE (the DI layer): the enrolled identity when
// present, else --from (core never derives self, CHAT-005/006).
func runMsgSend(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics msg send", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		thread     string
		kind       string
		text       string
		rating     int
		experience string
		recScope   string
		from       string
		stateDir   string
		asJSON     bool
		storeName  string
	)
	fs.StringVar(&thread, "thread", "", "thread id (grammar: admin:<dev> | peer:<a>+<b> | suggestion:<slug>) (required)")
	fs.StringVar(&kind, "kind", "chat", "message kind: chat | feedback")
	fs.StringVar(&text, "text", "", "chat message text (kind chat)")
	fs.IntVar(&rating, "rating", 0, "feedback rating 1..5 (kind feedback)")
	fs.StringVar(&experience, "experience", "", "feedback experience text (kind feedback)")
	fs.StringVar(&recScope, "rec-scope", "", "rec id the feedback is about (empty = general feedback)")
	fs.StringVar(&from, "from", "", "dev id stamped as From (dev-auth stand-in; the enrolled identity wins when present)")
	fs.StringVar(&stateDir, "state", "", "enrolled agent state dir for the From identity (optional)")
	fs.BoolVar(&asJSON, "json", true, "emit the enqueued record as JSON (default; the only format)")
	fs.StringVar(&storeName, "store", msg.StoreName, "config-relative NDJSON store name (tests/tooling)")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `tokenomics msg send — enqueue a message to the local outbox (headless)

usage:
  tokenomics msg send --thread ID --kind chat --text "..." [--from DEV]
  tokenomics msg send --thread ID --kind feedback --rating N --experience "..." [--rec-scope REC]

The send is consent-gated (the chat scope must be granted first: tokenomics
msg consent grant) and offline-safe: the record lands in the local outbox
NDJSON immediately with seq 0 and syncs on the next tick. Exit 0 on success,
1 on a store/consent error, 2 on a usage error.
`)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	_ = asJSON // send is inherently headless; JSON is the only format.
	if thread == "" {
		fs.Usage()
		fmt.Fprintf(stderr, "\ntokenomics msg send: --thread ID is required\n")
		return 2
	}

	var m msg.Message
	var err error
	switch kind {
	case "chat":
		if strings.TrimSpace(text) == "" {
			fs.Usage()
			fmt.Fprintf(stderr, "\ntokenomics msg send: --text is required for kind chat\n")
			return 2
		}
		m, err = msg.Chat(text, thread)
	case "feedback":
		m, err = msg.Feedback(rating, experience, recScope, thread)
	default:
		fs.Usage()
		fmt.Fprintf(stderr, "\ntokenomics msg send: unknown kind %q (want chat or feedback)\n", kind)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}

	// The DI-layer From stamp (CHAT-006): enrolled identity first, --from else.
	m.From = from
	if id, ierr := enroll.Load(stateDir); ierr == nil && id.DevID != "" {
		m.From = id.DevID
	}

	store, err := msg.OpenStore(storeName)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	uuid, err := store.Send(m)
	if err != nil {
		// ErrConsentRequired / ErrMessagingDisabled land here: exit 1 with the
		// honest reason on stderr — never a prompt (VAL-CHAT-018).
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	payload := msgSendPayload{SchemaVersion: msg.CurrentSchemaVersion}
	for _, om := range store.Outbox() {
		payload.QueueDepth++
		if om.ClientUUID == uuid {
			payload.Sent = *om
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

// msgReadPayload is the `msg read --json` shape: the advanced cursor plus the
// resulting authoritative badge.
type msgReadPayload struct {
	SchemaVersion string    `json:"schema_version"`
	ThreadID      string    `json:"thread_id"`
	ReadUpTo      int64     `json:"read_up_to"`
	Badge         msg.Badge `json:"badge"`
}

// runMsgRead implements `tokenomics msg read` (VAL-CHAT-018): advance a
// thread's ReadUpTo cursor (to --upto, or the thread's LastSeq when omitted)
// and report the resulting badge. Idempotent — the cursor never rewinds.
func runMsgRead(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics msg read", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		thread    string
		upto      int64
		asJSON    bool
		storeName string
	)
	fs.StringVar(&thread, "thread", "", "thread id to mark read (required)")
	fs.Int64Var(&upto, "upto", 0, "advance the read cursor to this seq (default: the thread's last seq)")
	fs.BoolVar(&asJSON, "json", true, "emit the advanced cursor + badge as JSON (default; the only format)")
	fs.StringVar(&storeName, "store", msg.StoreName, "config-relative NDJSON store name (tests/tooling)")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `tokenomics msg read — advance a thread's read cursor (headless)

usage:
  tokenomics msg read --thread ID [--upto SEQ]

Marks the thread read up to SEQ (or its newest message when --upto is
omitted) and prints the advanced cursor plus the resulting unread badge.
Exit 0 on success, 1 on a store error, 2 on a usage error.
`)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	_ = asJSON
	if thread == "" {
		fs.Usage()
		fmt.Fprintf(stderr, "\ntokenomics msg read: --thread ID is required\n")
		return 2
	}

	store, err := msg.OpenStore(storeName)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	if upto == 0 {
		threads, terr := store.Threads()
		if terr != nil {
			fmt.Fprintf(stderr, "tokenomics msg: %v\n", terr)
			return 1
		}
		for _, t := range threads {
			if t.ID == thread {
				upto = t.LastSeq
				break
			}
		}
	}
	if err := store.MarkRead(thread, upto); err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	badge, err := store.Unread()
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	data, err := json.MarshalIndent(msgReadPayload{
		SchemaVersion: msg.CurrentSchemaVersion,
		ThreadID:      thread,
		ReadUpTo:      upto,
		Badge:         badge,
	}, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, string(data))
	return 0
}

// msgConsentPayload is the `msg consent` JSON shape: the scope state plus the
// two-phase purge receipt when one exists (CHAT-015/016 observability).
type msgConsentPayload struct {
	SchemaVersion string            `json:"schema_version"`
	Scope         string            `json:"scope"`
	Granted       *bool             `json:"granted"` // null = never decided (default OFF)
	PurgeIntent   string            `json:"purge_intent,omitempty"`
	Purge         *msg.PurgeReceipt `json:"purge,omitempty"`
}

// runMsgConsent implements `tokenomics msg consent grant|revoke|status`: the
// non-interactive lifecycle of the ONE enumerated chat scope (CHAT-013/014).
// revoke runs the full DESIGN 10 sequence — scope flip + the two-phase local
// purge (LocalDoneAt stamped synchronously; CompletedAt only on server ack via
// the sync driver, CHAT-015/016).
func runMsgConsent(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics msg consent", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		asJSON    bool
		storeName string
	)
	fs.BoolVar(&asJSON, "json", true, "emit the consent state as JSON (default; the only format)")
	fs.StringVar(&storeName, "store", msg.StoreName, "config-relative NDJSON store name (tests/tooling)")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `tokenomics msg consent — the enumerated chat scope lifecycle (headless)

usage:
  tokenomics msg consent status
  tokenomics msg consent grant
  tokenomics msg consent revoke

One scope gates all dev→admin messaging (chat, feedback, suggestion —
CHAT-014). revoke also purges local bodies (two-phase: the provable server
receipt completes on the next sync ack). Exit 0 on success, 1 on a store
error, 2 on a usage error.
`)
	}
	// The action verb comes first; flags may follow it.
	if len(args) == 0 {
		fs.Usage()
		return 2
	}
	action := args[0]
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	_ = asJSON

	store, err := msg.OpenStore(storeName)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	switch action {
	case "status":
		// read-only
	case "grant":
		if err := store.SetChatConsent(true); err != nil {
			fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
			return 1
		}
	case "revoke":
		if err := store.SetChatConsent(false); err != nil {
			fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
			return 1
		}
		if _, err := store.Purge(msg.PurgeChat); err != nil {
			fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
			return 1
		}
	default:
		fs.Usage()
		fmt.Fprintf(stderr, "\ntokenomics msg consent: unknown action %q\n", action)
		return 2
	}

	payload := msgConsentPayload{
		SchemaVersion: msg.CurrentSchemaVersion,
		Scope:         msg.ConsentScopeChat,
		PurgeIntent:   string(store.PurgeIntent()),
		Purge:         store.PurgeState(),
	}
	if granted, set := store.ChatConsent(); set {
		payload.Granted = &granted
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, string(data))
	return 0
}
