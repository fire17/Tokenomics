// The dev↔dev social half of the headless `tokenomics msg` verb (T5, VAL-SOC-001
// /003): `msg chat <friend>` enqueues a peer chat on the peer:<a>+<b> thread via
// the T4 substrate, and `msg friends <action> <peer>` emits a friend-control
// frame. Both bind the built-but-unwired internal/core/social lane to the real
// local msg.Store — social owns the send-time friend/self/block guard; the store
// owns the durable outbox. Like every headless command: JSON on stdout, exit 0
// on success / 1 on a refusal-or-store error / 2 on a usage error, never a
// prompt, never a TUI launch, never a secret value.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/safeio"
	"tokenomics/internal/core/social"
	"tokenomics/internal/enroll"
)

// socialFriendsFile is the config-relative local friend-edge MIRROR the headless
// social verbs read for the send-time fast-path. The authoritative edge lives in
// spine (RES-FRIEND); offline this file is the last-synced projection, exactly as
// social.BlockList documents ("reconciled from the authoritative read on sync").
// It is read-only here — spine's sync writes it — so an absent file means "no
// known friends yet" and every chat honestly refuses until a sync lands.
const socialFriendsFile = "social_friends.json"

// storeSubstrate is the DI adapter binding social.Substrate to the local
// msg.Store plus the friend-edge mirror. It is the CLI twin of the TUI's
// base.SendMessage closure (main.go): it reuses msg.Compose + Store.Send (no
// parallel send path, VAL-SOC-002) and stamps From = the resolved self id — the
// one place identity meets messaging (core stays identity-free). sent records
// every emitted message so the caller can print the captured send.
type storeSubstrate struct {
	store   *msg.Store
	self    string
	friends []social.FriendView
	sent    []msg.Message
}

// Send delivers a fully-formed message (the friend-control / share path).
func (s *storeSubstrate) Send(m msg.Message) error {
	if m.From == "" {
		m.From = s.self
	}
	if _, err := s.store.Send(m); err != nil {
		return err
	}
	s.sent = append(s.sent, m)
	return nil
}

// SendMessage composes (kind, body) on threadID and sends it — the high-level
// chat path, mirroring the production TUI closure (msg.Compose + Store.Send).
func (s *storeSubstrate) SendMessage(threadID, kind string, body msg.SealedBody) error {
	m, err := msg.Compose(nil, kind, threadID, body) // nil ⇒ the wired DefaultSealer
	if err != nil {
		return err
	}
	m.From = s.self
	if _, err := s.store.Send(m); err != nil {
		return err
	}
	s.sent = append(s.sent, m)
	return nil
}

// Inbox returns every locally-stored inbound message across peer threads (the
// share/chat split source for social.Summary).
func (s *storeSubstrate) Inbox() []msg.Message {
	threads, err := s.store.Threads()
	if err != nil {
		return nil
	}
	var out []msg.Message
	for _, t := range threads {
		for _, p := range s.store.Inbox(t.ID) {
			out = append(out, *p)
		}
	}
	return out
}

// Friends returns the local friend-edge mirror projection (VAL-SOC-010 offline).
func (s *storeSubstrate) Friends() ([]social.FriendView, error) { return s.friends, nil }

// lastStored returns the durable outbox record for the most recent emitted
// message (At/ClientUUID stamped by Enqueue), falling back to the composed copy.
func (s *storeSubstrate) lastStored() msg.Message {
	if len(s.sent) == 0 {
		return msg.Message{}
	}
	last := s.sent[len(s.sent)-1]
	for _, om := range s.store.Outbox() {
		if om.ClientUUID == last.ClientUUID {
			return *om
		}
	}
	return last
}

// resolveSelfID stamps From: the enrolled spine identity when present, else the
// --from dev-auth stand-in (core never derives self — CHAT-005/006).
func resolveSelfID(from, stateDir string) string {
	if id, err := enroll.Load(stateDir); err == nil && id.DevID != "" {
		return id.DevID
	}
	return from
}

// loadFriendMirror reads the local friend-edge mirror from path (or the config
// default when path is empty). An absent file is not an error — it yields an
// empty mirror (offline: no known friends). The file is a JSON array of
// {peer, state} objects mapping onto social.FriendView.
func loadFriendMirror(path string) ([]social.FriendView, error) {
	if path == "" {
		p, err := safeio.ConfigPath(socialFriendsFile)
		if err != nil {
			return nil, nil // no config dir ⇒ empty mirror, never a hard error
		}
		if _, statErr := os.Stat(p); statErr != nil {
			return nil, nil // absent ⇒ empty mirror
		}
		path = p
	}
	data, err := safeio.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw []struct {
		Peer  string `json:"peer"`
		State string `json:"state"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("friend mirror %s: %w", path, err)
	}
	out := make([]social.FriendView, 0, len(raw))
	for _, r := range raw {
		out = append(out, social.FriendView{Peer: r.Peer, State: social.FriendState(r.State)})
	}
	return out, nil
}

// defaultFriendMirror reads the config-default local friend-edge mirror
// (social_friends.json) projected to []social.FriendView — the authoritative
// local read that backs the TUI view-friends surface (FRIENDSM-013,
// tui.RunOptions.LoadFriends). An absent mirror is an empty list, never an error.
func defaultFriendMirror() ([]social.FriendView, error) { return loadFriendMirror("") }

// newSocial builds a social.Social over the local store + friend mirror,
// reconciling the local block mirror from any edge in state "blocked" so the
// send-time block guard (VAL-SOC-003) fires offline.
func newSocial(storeName, from, stateDir, friendsPath string) (*social.Social, *storeSubstrate, error) {
	store, err := msg.OpenStore(storeName)
	if err != nil {
		return nil, nil, err
	}
	friends, err := loadFriendMirror(friendsPath)
	if err != nil {
		return nil, nil, err
	}
	self := resolveSelfID(from, stateDir)
	sub := &storeSubstrate{store: store, self: self, friends: friends}
	s := social.New(sub, self)
	var blocked []string
	for _, f := range friends {
		if f.State == social.Blocked {
			blocked = append(blocked, f.Peer)
		}
	}
	s.Blocks.Reconcile(blocked)
	return s, sub, nil
}

// runMsgChat implements `tokenomics msg chat <friend> --text "..."` (VAL-SOC-001
// /003): enqueue a peer chat on the peer:<a>+<b> thread via the T4 substrate. The
// send is REFUSED (exit 1, zero outbound) when <friend> is not an accepted
// friend, is self, or is blocked (social owns the guard; spine re-checks at
// ingress). Exit 0 on success emitting the enqueued record as JSON.
func runMsgChat(args []string, stdout, stderr *os.File) int {
	// <friend> is the first positional (before any flag).
	var peer string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		peer, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("tokenomics msg chat", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		text        string
		from        string
		stateDir    string
		storeName   string
		friendsPath string
	)
	fs.StringVar(&text, "text", "", "chat message text (required)")
	fs.StringVar(&from, "from", "", "dev id stamped as From (dev-auth stand-in; the enrolled identity wins when present)")
	fs.StringVar(&stateDir, "state", "", "enrolled agent state dir for the From identity (optional)")
	fs.StringVar(&storeName, "store", msg.StoreName, "config-relative NDJSON store name (tests/tooling)")
	fs.StringVar(&friendsPath, "friends", "", "path to the local friend-edge mirror JSON (default: config social_friends.json)")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `tokenomics msg chat — send a dev↔dev chat to a friend (headless)

usage:
  tokenomics msg chat <friend> --text "..." [--from DEV]

Enqueues a chat on the peer:<a>+<b> thread via the messaging substrate. The
send is refused (exit 1, nothing emitted) when the target is not an accepted
friend, is self, or is blocked. Chat rides the opt-in chat consent scope
(grant it first: tokenomics msg consent grant). Exit 0 on success, 1 on a
refusal/store error, 2 on a usage error.
`)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if peer == "" {
		fs.Usage()
		fmt.Fprintf(stderr, "\ntokenomics msg chat: <friend> is required\n")
		return 2
	}
	if strings.TrimSpace(text) == "" {
		fs.Usage()
		fmt.Fprintf(stderr, "\ntokenomics msg chat: --text is required\n")
		return 2
	}

	s, sub, err := newSocial(storeName, from, stateDir, friendsPath)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	if err := s.Chat(peer, text); err != nil {
		// Refusal (non-friend/self/blocked, VAL-SOC-003) OR a store/consent/cap
		// error (VAL-SOC-006): explicit reason on stderr, never a silent drop.
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}

	payload := msgSendPayload{
		SchemaVersion: msg.CurrentSchemaVersion,
		Sent:          sub.lastStored(),
		QueueDepth:    len(sub.store.Outbox()),
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, string(data))
	return 0
}

// friendsPayload is the `msg friends` JSON shape: the emitted friend-control
// message (kind friend-msg) plus the resulting outbox depth.
type friendsPayload struct {
	SchemaVersion string      `json:"schema_version"`
	Action        string      `json:"action"`
	Peer          string      `json:"peer"`
	Emitted       msg.Message `json:"emitted"`
	QueueDepth    int         `json:"queue_depth"`
}

// runMsgFriends implements `tokenomics msg friends <action> <peer>`
// (request/accept/decline/cancel/unfriend/block/unblock): emit ONE friend-control
// frame for spine to apply (social is never the friend-state authority — the
// local edge only reconciles from a server sync). Exit 0 emitting the enqueued
// friend-msg as JSON; a bad verb/peer is a usage error (exit 2).
func runMsgFriends(args []string, stdout, stderr *os.File) int {
	usage := func() {
		fmt.Fprintf(stderr, `tokenomics msg friends — manage dev↔dev friend edges (headless)

usage:
  tokenomics msg friends <action> <peer> [--from DEV]

actions: request · accept · decline · cancel · unfriend · block · unblock

Emits one friend-control frame on the peer:<a>+<b> thread for the server to
apply (spine is the sole friend-state authority; the local view reconciles on
the next sync). Exit 0 on success, 1 on a store error, 2 on a usage error.
`)
	}
	if len(args) < 2 || strings.HasPrefix(args[0], "-") || strings.HasPrefix(args[1], "-") {
		usage()
		return 2
	}
	action, peer := social.FriendAction(args[0]), args[1]
	valid := false
	for _, a := range social.Actions {
		if a == action {
			valid = true
			break
		}
	}
	if !valid {
		usage()
		fmt.Fprintf(stderr, "\ntokenomics msg friends: unknown action %q\n", action)
		return 2
	}

	fs := flag.NewFlagSet("tokenomics msg friends", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var from, stateDir, storeName, friendsPath string
	fs.StringVar(&from, "from", "", "dev id stamped as From (dev-auth stand-in; the enrolled identity wins when present)")
	fs.StringVar(&stateDir, "state", "", "enrolled agent state dir for the From identity (optional)")
	fs.StringVar(&storeName, "store", msg.StoreName, "config-relative NDJSON store name (tests/tooling)")
	fs.StringVar(&friendsPath, "friends", "", "path to the local friend-edge mirror JSON (default: config social_friends.json)")
	fs.Usage = usage
	if err := fs.Parse(args[2:]); err != nil {
		return 2
	}

	s, sub, err := newSocial(storeName, from, stateDir, friendsPath)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	if err := s.SetFriend(peer, action); err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}

	payload := friendsPayload{
		SchemaVersion: msg.CurrentSchemaVersion,
		Action:        string(action),
		Peer:          peer,
		Emitted:       sub.lastStored(),
		QueueDepth:    len(sub.store.Outbox()),
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics msg: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, string(data))
	return 0
}
