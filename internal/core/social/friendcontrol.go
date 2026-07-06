package social

import (
	"encoding/json"
	"fmt"
)

// FriendControl is the typed, versioned friend-control frame social OWNS and is
// the sole marshaller of (VAL-FRIENDSM-006, RES-FRIEND). It is carried opaquely
// inside Message.Body for kind "friend-msg"; spine is the authoritative decoder
// + applier. The JSON shape is EXACTLY {schema_version, action, peer} and it
// round-trips byte-for-byte — the T2 parity golden pins it to spine's ingest
// interpreter so the frame cannot silently drift between the two tracks
// (VAL-FRIENDSM-007).
type FriendControl struct {
	SchemaVersion string       `json:"schema_version"`
	Action        FriendAction `json:"action"`
	Peer          string       `json:"peer"`
}

// NewFriendControl builds a control frame at the current SchemaVersion.
func NewFriendControl(action FriendAction, peer string) FriendControl {
	return FriendControl{SchemaVersion: SchemaVersion, Action: action, Peer: peer}
}

// Marshal encodes the frame to its exact {schema_version,action,peer} bytes.
func (fc FriendControl) Marshal() ([]byte, error) { return json.Marshal(fc) }

// ParseFriendControl decodes a friend-control frame from body bytes. NOTE: the
// decoded Peer/Action are ADVISORY — authorization keys off the server-stamped
// Message.From, never this body (VAL-SOC-016).
func ParseFriendControl(body []byte) (FriendControl, error) {
	var fc FriendControl
	if err := json.Unmarshal(body, &fc); err != nil {
		return FriendControl{}, fmt.Errorf("social: parse friend-control: %w", err)
	}
	return fc, nil
}
