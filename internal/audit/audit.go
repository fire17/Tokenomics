package audit

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
)

// GenesisHash is the prev_hash the first entry chains from. A fixed, non-empty
// anchor so an attacker cannot forge a "first" entry by leaving prev_hash empty.
const GenesisHash = "genesis"

// Entry is one append-only audit record. Seq is the 1-based position in the
// chain. Actor/Role identify WHO acted (the authenticated principal); Action/Target
// identify WHAT they did and on WHAT. Detail carries structured, non-secret
// context (never a chat body, credential, or PII value). PrevHash/EntryHash are
// the tamper-evidence chain; EntryHash is derived, never client-supplied.
type Entry struct {
	Seq       int64             `json:"seq"`
	At        time.Time         `json:"at"`
	Actor     string            `json:"actor"`
	Role      string            `json:"role"`
	Action    string            `json:"action"`
	Target    string            `json:"target"`
	Detail    map[string]string `json:"detail,omitempty"`
	PrevHash  string            `json:"prev_hash"`
	EntryHash string            `json:"entry_hash"`
}

// content is the hashed projection of an Entry: everything that identifies the
// record EXCEPT the chain hashes themselves. Marshaled with encoding/json, which
// sorts map keys, so the canonical bytes are deterministic for a given value. At
// is reduced to unix-nanos so the hash does not depend on time-zone formatting.
type content struct {
	Seq    int64             `json:"seq"`
	AtNano int64             `json:"at_nano"`
	Actor  string            `json:"actor"`
	Role   string            `json:"role"`
	Action string            `json:"action"`
	Target string            `json:"target"`
	Detail map[string]string `json:"detail,omitempty"`
}

// CanonicalBytes returns the deterministic hashed projection of e (all
// identifying fields except the chain hashes). It is what ChainHash folds into
// the chain, so mutating ANY of these fields on a stored row breaks verification.
func (e Entry) CanonicalBytes() []byte {
	b, _ := json.Marshal(content{
		Seq:    e.Seq,
		AtNano: e.At.UTC().UnixNano(),
		Actor:  e.Actor,
		Role:   e.Role,
		Action: e.Action,
		Target: e.Target,
		Detail: e.Detail,
	})
	return b
}

// ChainHash computes entry_hash = H(prev_hash ‖ entry) as a hex string. prev is
// the previous entry's EntryHash (GenesisHash for the first entry).
func ChainHash(prev string, e Entry) string {
	h := sha256.New()
	h.Write([]byte(prev))
	h.Write([]byte(e.CanonicalBytes()))
	return hex.EncodeToString(h.Sum(nil))
}

// Seal fills e.PrevHash and e.EntryHash so it chains onto prev (the previous
// entry's EntryHash, or GenesisHash for the first). The caller has already set
// Seq/At/Actor/Role/Action/Target/Detail.
func Seal(prev string, e Entry) Entry {
	e.PrevHash = prev
	e.EntryHash = ChainHash(prev, e)
	return e
}

// VerifyChain walks entries in order and recomputes each entry_hash. It returns
// ok=true (brokenAt = -1) for an intact chain. On the first entry whose stored
// PrevHash/EntryHash does not match the recomputed value — an altered field, a
// deleted predecessor, or a reordering — it returns that entry's index and
// ok=false. An empty chain verifies clean.
func VerifyChain(entries []Entry) (brokenAt int, ok bool) {
	prev := GenesisHash
	for i, e := range entries {
		if e.PrevHash != prev {
			return i, false
		}
		if ChainHash(prev, e) != e.EntryHash {
			return i, false
		}
		prev = e.EntryHash
	}
	return -1, true
}
