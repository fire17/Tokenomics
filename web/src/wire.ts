// Messaging wire types for the SPA — the decode target of the
// wire.Message ≡ msg.Message mirror (RES-2/RES-5).
//
// `seq` is a SIGNED 64-bit integer (SPA-029): the server assigns ≥1, and 0 is
// the unsent-local sentinel. A JS `number` silently rounds above 2^53-1, so seq
// is decoded to a `bigint`, precision-preserving for the full int64 range. The
// decode reads the raw digits (JSON.parse source access when available, a
// digit-preserving pre-pass otherwise) — it never round-trips through a float.

export interface WireMessage {
  schema_version: string;
  id: string;
  thread_id: string;
  from: string;
  kind: string;
  seq: bigint; // int64; 0n = unsent-local sentinel, server assigns >= 1
  at: string;
  body?: unknown;
  client_uuid?: string;
}

/** SeqUnsent is the unsent-local sentinel (server has not assigned a seq). */
export const SeqUnsent = 0n;

/** isUnsent reports whether the message has no server-assigned seq yet. */
export function isUnsent(m: WireMessage): boolean {
  return m.seq === SeqUnsent;
}

// hasParseSource: modern engines expose the raw source text of each primitive
// to the JSON.parse reviver (context.source) — the lossless path.
const hasParseSource = (() => {
  let ok = false;
  try {
    JSON.parse('9007199254740993', (_k, _v, ctx?: { source?: string }) => {
      ok = typeof ctx?.source === 'string';
      return null;
    });
  } catch {
    ok = false;
  }
  return ok;
})();

/** decodeSeq converts a raw seq JSON value to bigint, rejecting non-integers. */
function decodeSeq(raw: string | number | bigint): bigint {
  if (typeof raw === 'bigint') return raw;
  if (typeof raw === 'number') {
    if (!Number.isSafeInteger(raw)) {
      throw new Error('seq exceeds float precision; decode from source text');
    }
    return BigInt(raw);
  }
  if (!/^-?\d+$/.test(raw)) {
    throw new Error('seq is not an integer: ' + raw);
  }
  return BigInt(raw);
}

/**
 * decodeMessage parses one wire/msg Message JSON document, typing `seq` as a
 * precision-safe bigint (int64). Works on engines with and without
 * JSON.parse source access.
 */
export function decodeMessage(text: string): WireMessage {
  if (hasParseSource) {
    const obj = JSON.parse(text, function (key, value, ctx?: { source?: string }) {
      if (key === 'seq' && typeof value === 'number' && ctx?.source) {
        return decodeSeq(ctx.source);
      }
      return value;
    });
    return normalize(obj);
  }
  // Fallback: quote the top-level "seq" number before parsing so its digits
  // survive, then convert to bigint.
  const quoted = text.replace(/"seq"(\s*):(\s*)(-?\d+)/, '"seq"$1:$2"$3"');
  const obj = JSON.parse(quoted);
  return normalize(obj);
}

function normalize(obj: Record<string, unknown>): WireMessage {
  const m = obj as unknown as WireMessage;
  m.seq = decodeSeq(obj.seq as string | number | bigint);
  return m;
}
