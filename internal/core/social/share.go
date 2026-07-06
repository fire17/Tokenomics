package social

import (
	"encoding/json"
	"errors"
	"fmt"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/profile"
	"tokenomics/internal/core/registry"
)

// maxShareBodyBytes is the T4 256 KB message-body cap. A config share whose
// marshalled SealedBody exceeds it refuses-send (SEAM-BUNDLE-CHUNK is a NAMED,
// not-built seam — v1 refuses rather than chunks, VAL-SHARE-005/P26).
const maxShareBodyBytes = 256 * 1024

// ErrProfileShareUnavailable gates --with-profile until the SealedBody.Choices
// carrier lands (VAL-SHARE-008). NOTE: the carrier IS present in this tree
// (msg.SealedBody.Choices exists), so PackShare populates it; this sentinel is
// retained for the DI layer to return exit-2 against an older msg build lacking
// the carrier.
var ErrProfileShareUnavailable = errors.New("social: profile-share not yet available")

// PackShare builds an outbox kind:"share" Message on the peer:<a>+<b> thread
// carrying authored recs VERBATIM (RES-17, no third schema). A SINGLE rec fills
// SealedBody.Rec AND the top-level Message.Rec v1 projection so T4's Validate
// cheap-gate and the server-visible projection both fire (VAL-SHARE-001); several
// recs fill SealedBody.Recs with no top-level projection (VAL-SHARE-002). Every
// rec runs NormalizeAuthored+Validate at SEND as the cheap-gate — an invalid rec
// REFUSES-SEND (VAL-SHARE-004, never a partial send). withProfile marshals the
// whitelisted SharedChoices into SealedBody.Choices (VAL-SHARE-006); the default
// (no flag) is rec-set ONLY, leaving Choices empty (VAL-SOC-012). The per-share
// BundleID is the message ClientUUID (VAL-SHARE-003), stamped by the DI Enqueue.
func (s *Social) PackShare(peer string, recs []registry.Recommendation, note string, withProfile bool, prof *profile.Profile) (msg.Message, error) {
	if err := s.canAddress(peer); err != nil {
		return msg.Message{}, err
	}
	return PackShareFor(s.Self, peer, recs, note, withProfile, prof)
}

// PackShareFor is PackShare's substrate-free core: it builds the identical
// kind:"share" outbox Message WITHOUT the friend fast-path. It is the DI /
// headless-CLI entrypoint where the authoritative friend edge is not locally
// readable (spine independently re-checks friendship at ingress — VAL-SOC-003),
// so a purely-local `tokenomics msg share` can pack a share for the peer thread
// and let the server gate it. Every rec still runs NormalizeAuthored+Validate as
// the SEND cheap-gate (VAL-SHARE-004) and the 256 KB body cap still refuses-send
// (VAL-SHARE-005); the single-vs-config projection and the no-third-schema
// SealedBody carrier are unchanged (VAL-SHARE-001/002, RES-17).
func PackShareFor(self, peer string, recs []registry.Recommendation, note string, withProfile bool, prof *profile.Profile) (msg.Message, error) {
	if self == "" || peer == "" || self == peer {
		return msg.Message{}, fmt.Errorf("social: share needs a distinct, non-self peer")
	}
	if len(recs) == 0 {
		return msg.Message{}, fmt.Errorf("social: share needs at least one recommendation")
	}
	normalized := make([]registry.Recommendation, len(recs))
	for i := range recs {
		r := recs[i]
		r.NormalizeAuthored()
		if err := r.Validate(); err != nil { // cheap-gate at SEND (VAL-SHARE-004)
			return msg.Message{}, fmt.Errorf("social: share rec %d (%s): %w", i, r.ID, err)
		}
		normalized[i] = r
	}

	sb := msg.SealedBody{Text: note}
	m := msg.Message{
		SchemaVersion: msg.CurrentSchemaVersion,
		ThreadID:      msg.PeerThread(self, peer),
		Kind:          KindShare, // single canonical share kind (wire.OutboxKinds member)
		EnvelopeV:     "1",
	}
	if len(normalized) == 1 {
		sb.Rec = &normalized[0]
		m.Rec = &normalized[0] // top-level v1 projection (T4 Validate cheap-gate + server-visible)
	} else {
		sb.Recs = normalized
	}
	if withProfile {
		if prof == nil {
			return msg.Message{}, fmt.Errorf("social: --with-profile needs a profile")
		}
		choices, err := MarshalSharedChoices(*prof)
		if err != nil {
			return msg.Message{}, err
		}
		sb.Choices = choices
	}

	body, err := json.Marshal(sb)
	if err != nil {
		return msg.Message{}, fmt.Errorf("social: marshal share body: %w", err)
	}
	if len(body) > maxShareBodyBytes {
		return msg.Message{}, fmt.Errorf("social: share body %d bytes exceeds the %d-byte cap (SEAM-BUNDLE-CHUNK not built)", len(body), maxShareBodyBytes)
	}
	m.Body = body
	return m, nil
}

// Share packs and sends a share in one step (the CLI path). A pack-time error
// (invalid rec, over-cap, non-friend) refuses BEFORE any outbound is emitted.
func (s *Social) Share(peer string, recs []registry.Recommendation, note string, withProfile bool, prof *profile.Profile) error {
	m, err := s.PackShare(peer, recs, note, withProfile, prof)
	if err != nil {
		return err
	}
	return s.Sub.Send(m)
}
