import { concat, sha256 } from "./noise.js";

export const BUCKETS = [1024, 4096, 16384];
export const TAG_LEN = 16;
export const RELAY_HOST = "relay.example.test";
const MESSAGE_FIELDS = new Set(["id", "kind", "loop", "action", "issuedAt", "expiresAt", "digest", "challenge", "token", "body", "outcome", "reason"]);
export const RESTRICT_LIFETIME_MS = 10 * 60 * 1000;
export const PERSON_ONLY_LIFETIME_MS = 2 * 60 * 1000;
const PROLOGUE_LABEL = "looptender-relay/1";
const CODE_ALPHABET = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789";
const FIELDS = ["id", "kind", "loop", "action", "issuedAt", "expiresAt", "digest", "challenge", "token", "body", "outcome", "reason"];
const encoder = new TextEncoder();
const decoder = new TextDecoder("utf-8", { fatal: true });

export class FrameError extends Error {
  constructor(message) {
    super(message);
    this.name = "FrameError";
  }
}

export function b64url(bytes) {
  let s = "";
  for (const b of bytes) s += String.fromCharCode(b);
  return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

export function fromB64url(s) {
  if (typeof s !== "string" || !/^[A-Za-z0-9_-]*$/.test(s)) throw new FrameError("relay: not base64url");
  const pad = s.length % 4 === 0 ? "" : "=".repeat(4 - (s.length % 4));
  const bin = atob(s.replace(/-/g, "+").replace(/_/g, "/") + pad);
  return Uint8Array.from(bin, (c) => c.charCodeAt(0));
}

export function prologue(relayAddr, deviceID) {
  return encoder.encode(`${PROLOGUE_LABEL}\u0000${relayAddr}\u0000${deviceID}`);
}

export function pad(message) {
  const clean = {};
  for (const k of FIELDS) if (message[k] !== undefined && message[k] !== "") clean[k] = message[k];
  if (!clean.issuedAt) clean.issuedAt = new Date(0).toISOString();
  if (!clean.expiresAt) clean.expiresAt = new Date(0).toISOString();
  const json = encoder.encode(JSON.stringify(clean));
  const need = json.length + 2 + TAG_LEN;
  const size = BUCKETS.find((b) => need <= b);
  if (!size) throw new FrameError("relay: a message does not fit the largest frame");
  const out = new Uint8Array(size - TAG_LEN);
  new DataView(out.buffer).setUint16(0, json.length);
  out.set(json, 2);
  return out;
}

export function unpad(plain) {
  if (!BUCKETS.some((b) => plain.length === b - TAG_LEN)) throw new FrameError("relay: a frame is malformed");
  const n = new DataView(plain.buffer, plain.byteOffset, plain.byteLength).getUint16(0);
  if (n > plain.length - 2) throw new FrameError("relay: a frame is malformed");
  if (plain.subarray(2 + n).some((c) => c !== 0)) throw new FrameError("relay: a frame is malformed");
  let m;
  try {
    m = JSON.parse(decoder.decode(plain.subarray(2, 2 + n)));
  } catch {
    throw new FrameError("relay: a frame is malformed");
  }
  if (typeof m !== "object" || m === null || Array.isArray(m)) throw new FrameError("relay: a frame is malformed");
  if (Object.keys(m).some((k) => !MESSAGE_FIELDS.has(k))) throw new FrameError("relay: a frame has an unknown field");
  if (!m.id || !m.kind) throw new FrameError("relay: a frame is malformed");
  return m;
}

export function parseFragment(hash) {
  const params = new URLSearchParams(hash.replace(/^#/, ""));
  const seen = new Set();
  for (const [k] of params) {
    if (!"vrdkpt".includes(k) || k.length !== 1 || seen.has(k)) throw new FrameError("relay: the pairing link is malformed");
    seen.add(k);
  }
  if (params.get("v") !== "1" || params.get("r") !== RELAY_HOST || !params.get("d")) throw new FrameError("relay: the pairing link is malformed");
  const bytes = (k, n) => {
    const b = fromB64url(params.get(k) ?? "");
    if (b.length !== n) throw new FrameError("relay: the pairing link is malformed");
    return b;
  };
  return { relayAddr: params.get("r"), deviceID: params.get("d"), deviceStatic: bytes("k", 32), psk: bytes("p", 32), pairingToken: bytes("t", 16) };
}

export async function comparisonCode(handshakeHash) {
  const h = await sha256(concat(encoder.encode("looptender-relay pairing code\u0000"), handshakeHash));
  let v = new DataView(h.buffer).getUint32(0);
  let out = "";
  for (let i = 0; i < 6; i++) {
    out += CODE_ALPHABET[v & 31];
    v >>>= 5;
  }
  return out;
}

export function message(kind, fields = {}, now = Date.now(), id = crypto.randomUUID()) {
  const life = kind === "prepare" || kind === "confirm" ? PERSON_ONLY_LIFETIME_MS : RESTRICT_LIFETIME_MS;
  return { id, kind, issuedAt: new Date(now).toISOString(), expiresAt: new Date(now + life).toISOString(), ...fields };
}
