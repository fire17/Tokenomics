package wire

import (
	"strconv"
	"strings"
)

// InboxResponse is the GET /v1/inbox?since=N body: the messages after the cursor
// plus the Next cursor for the following page (VAL-PROTO-001). The server is
// authoritative for which messages a caller sees and their per-thread ordering;
// this is the transport shape both sides agree on.
type InboxResponse struct {
	Messages []Message `json:"messages"`
	Next     int64     `json:"next"`
}

// OutboxResponse is the POST /v1/outbox body: the server-assigned per-thread seq
// (≥1) for the accepted envelope (VAL-PROTO-002). A re-POST of an identical
// Envelope.ID returns the SAME seq (server dedupe); the wire shape is unchanged.
type OutboxResponse struct {
	Seq int64 `json:"seq"`
}

// SelectAfter is a pure cursor helper for the /v1/inbox pull path: given messages
// already ordered by ascending per-thread seq, it returns those with Seq > since
// and the Next cursor (the last returned seq, or since when the page is empty).
// It is transport-side convenience; the server owns authority over which messages
// a caller may read (VAL-PROTO-001).
func SelectAfter(msgs []Message, since int64) (page []Message, next int64) {
	next = since
	for _, m := range msgs {
		if m.Seq > since {
			page = append(page, m)
			if m.Seq > next {
				next = m.Seq
			}
		}
	}
	return page, next
}

// SSE event names for the agent stream GET /v1/nudge and the admin stream
// GET /v1/fleet/events (RES-16). An unknown event name is tolerated (log+ack),
// exactly like an unknown Envelope Kind (ADR-18).
const (
	EventDesiredChanged = "desired-changed"
	EventInbox          = "inbox"
	EventFreeze         = "freeze"
)

// sseEvents is the set of event names this build recognizes.
var sseEvents = map[string]bool{
	EventDesiredChanged: true,
	EventInbox:          true,
	EventFreeze:         true,
}

// KnownEvent reports whether name is an SSE event this build recognizes. An
// unknown event decodes cleanly (SSEFrame preserves the name); this is the
// log+ack discriminator (VAL-WIRE-005 symmetry).
func KnownEvent(name string) bool { return sseEvents[name] }

// SSEFrame is one Server-Sent-Events message. ID is the event id a client echoes
// as Last-Event-ID to resume without gap or dup (VAL-PROTO-003). Data is the
// opaque payload (e.g. a marshalled InboxEvent for EventInbox).
type SSEFrame struct {
	ID    string
	Event string
	Data  []byte
}

// Encode renders the frame in SSE wire form: an optional "id:" line, an optional
// "event:" line, one "data:" line per payload line, terminated by a blank line.
func (f SSEFrame) Encode() []byte {
	var b strings.Builder
	if f.ID != "" {
		b.WriteString("id: ")
		b.WriteString(f.ID)
		b.WriteByte('\n')
	}
	if f.Event != "" {
		b.WriteString("event: ")
		b.WriteString(f.Event)
		b.WriteByte('\n')
	}
	for _, line := range strings.Split(string(f.Data), "\n") {
		b.WriteString("data: ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	return []byte(b.String())
}

// DecodeSSEFrame parses a single SSE event block. It is tolerant: unknown fields
// and comment (":") lines are ignored, an unknown event name is preserved in
// Event, and malformed input never panics — it yields a best-effort frame. Data
// lines are rejoined with "\n" (the SSE contract). It never returns an error, by
// design, so the decode path stays forward-compatible (log+ack).
func DecodeSSEFrame(raw []byte) SSEFrame {
	var f SSEFrame
	var data []string
	seenData := false
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" || strings.HasPrefix(line, ":") {
			continue // dispatch boundary / comment
		}
		field, value, found := strings.Cut(line, ":")
		if !found {
			field, value = line, ""
		}
		value = strings.TrimPrefix(value, " ") // SSE strips one leading space
		switch field {
		case "id":
			f.ID = value
		case "event":
			f.Event = value
		case "data":
			data = append(data, value)
			seenData = true
		}
	}
	if seenData {
		f.Data = []byte(strings.Join(data, "\n"))
	}
	return f
}

// InboxEvent is the payload of an EventInbox SSE frame: a hint of the lowest new
// seq so the agent can pull GET /v1/inbox?since=<hint-1> (RES-16). It is a hint
// only — the pull path is authoritative, so a missed nudge loses no state.
type InboxEvent struct {
	Since int64 `json:"since"`
}

// EventID renders a monotonic SSE event id from a stream sequence number. The
// server increments this per emitted event; a reconnect carrying it as
// Last-Event-ID replays only later events (VAL-PROTO-003).
func EventID(n int64) string { return strconv.FormatInt(n, 10) }

// ParseEventID parses an SSE event id produced by EventID. ok is false for an
// empty or non-numeric id (a client that never received one).
func ParseEventID(id string) (n int64, ok bool) {
	if id == "" {
		return 0, false
	}
	v, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}
