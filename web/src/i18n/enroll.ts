// enroll view catalog fragment (VAL-UI-007, board #15).
//
// These strings were MOVED verbatim out of the base `en` catalog: every key here is
// referenced ONLY by the enroll view, which is a dynamic-import chunk (lazyviews.tsx).
// The base catalog shipped all 562 keys on first paint — 28 KB raw, larger than
// preact itself — to render a landing route that uses ~160 of them.
//
// The view module imports this fragment and merges it via addCatalog() at CHUNK-EVAL
// time, i.e. before any of its components render. t() falls back to `en` anyway, so
// there is no async loader, no race, and no window in which a raw key could reach a
// user. Locale swaps are unaffected: setCatalog() still layers over `en`, and t()
// resolves active[key] ?? en[key].
import type { Catalog } from '../i18n.js';

export const enrollCatalog: Catalog = {
  'enroll.col_created': 'Created',
  'enroll.copy': 'Copy',
  'enroll.col_created_by': 'Created by',
  'enroll.col_expires': 'Expires',
  'enroll.col_note': 'Note',
  'enroll.expires': 'Expires',
  'enroll.gated': 'Ask an owner/admin to manage enrollment tokens.',
  'enroll.install_cmd': 'Install command',
  'enroll.intro': 'Mint a single-use token, then run its install command on the device to bring it into the fleet. The token is shown once and expires if it goes unused.',
  'enroll.load_error': 'Could not load enrollment tokens. Retry in a moment.',
  'enroll.mint_failed': 'Could not mint a token. Retry in a moment.',
  'enroll.revoke_error': 'Could not revoke the token. Retry in a moment.',
  'enroll.loading': 'Loading…',
  'enroll.mint': 'Mint enrollment token',
  'enroll.none_pending': 'No tokens waiting to be claimed. Mint one above to enroll a device.',
  'enroll.pending_title': 'Pending tokens',
  'enroll.revoke': 'Revoke',
  'enroll.revoke_confirm_body': 'This token can no longer be used to enroll a device. This cannot be undone.',
  'enroll.revoke_confirm_title': 'Revoke enrollment token?',
  'enroll.revoke_failed': 'revoke failed: {status}',
  'enroll.revoking': 'revoking…',
  'enroll.title': 'Device enrollment',
  'enroll.token': 'Token',
};
