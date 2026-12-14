const subtle = globalThis.crypto.subtle;
const KEY_LEN = 32;
const TAG_LEN = 16;
const PKCS8_X25519 = Uint8Array.from([0x30, 0x2e, 0x02, 0x01, 0x00, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x6e, 0x04, 0x22, 0x04, 0x20]);
const encoder = new TextEncoder();

export const PROTOCOL_IK = "Noise_IK_25519_AESGCM_SHA256";
export const PROTOCOL_IKPSK2 = "Noise_IKpsk2_25519_AESGCM_SHA256";

export const MAX_NONCE = 0xffffffffffffffffn;

export class NonceExhaustedError extends Error {
  constructor() {
    super("relay: the session ran out of nonces");
    this.name = "NonceExhaustedError";
  }
}

export class DecryptError extends Error {
  constructor() {
    super("relay: a frame did not decrypt");
    this.name = "DecryptError";
  }
}

export function concat(...parts) {
  const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
  let at = 0;
  for (const p of parts) {
    out.set(p, at);
    at += p.length;
  }
  return out;
}

export async function sha256(data) {
  return new Uint8Array(await subtle.digest("SHA-256", data));
}

async function hmac(key, ...data) {
  const k = await subtle.importKey("raw", key, { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  return new Uint8Array(await subtle.sign("HMAC", k, concat(...data)));
}

async function hkdf(ck, ikm, outputs) {
  const temp = await hmac(ck, ikm);
  const o1 = await hmac(temp, Uint8Array.of(1));
  const o2 = await hmac(temp, o1, Uint8Array.of(2));
  if (outputs === 2) return [o1, o2];
  const o3 = await hmac(temp, o2, Uint8Array.of(3));
  return [o1, o2, o3];
}

export async function generateStatic(extractable = false) {
  return subtle.generateKey({ name: "X25519" }, extractable, ["deriveBits"]);
}

export async function publicBytes(keyPair) {
  return new Uint8Array(await subtle.exportKey("raw", keyPair.publicKey));
}

export async function importPublic(raw) {
  return subtle.importKey("raw", raw, { name: "X25519" }, true, []);
}

export async function importPrivate(raw) {
  const privateKey = await subtle.importKey("pkcs8", concat(PKCS8_X25519, raw), { name: "X25519" }, false, ["deriveBits"]);
  const base = new Uint8Array(32);
  base[0] = 9;
  const pub = new Uint8Array(await subtle.deriveBits({ name: "X25519", public: await importPublic(base) }, privateKey, 256));
  return { privateKey, publicKey: await importPublic(pub) };
}

async function dh(keyPair, pub) {
  return new Uint8Array(await subtle.deriveBits({ name: "X25519", public: pub }, keyPair.privateKey, 256));
}

function nonce(n) {
  const out = new Uint8Array(12);
  new DataView(out.buffer).setBigUint64(4, n);
  return out;
}

export class CipherState {
  constructor(key) {
    this.key = key;
    this.n = 0n;
  }
  async encrypt(ad, plaintext) {
    if (!this.key) return Uint8Array.from(plaintext);
    if (this.n >= MAX_NONCE) throw new NonceExhaustedError();
    const k = await subtle.importKey("raw", this.key, "AES-GCM", false, ["encrypt"]);
    const out = new Uint8Array(await subtle.encrypt({ name: "AES-GCM", iv: nonce(this.n), additionalData: ad, tagLength: 128 }, k, plaintext));
    this.n += 1n;
    return out;
  }
  async decrypt(ad, ciphertext) {
    if (!this.key) return Uint8Array.from(ciphertext);
    if (this.n >= MAX_NONCE) throw new NonceExhaustedError();
    const k = await subtle.importKey("raw", this.key, "AES-GCM", false, ["decrypt"]);
    let out;
    try {
      out = new Uint8Array(await subtle.decrypt({ name: "AES-GCM", iv: nonce(this.n), additionalData: ad, tagLength: 128 }, k, ciphertext));
    } catch {
      throw new DecryptError();
    }
    this.n += 1n;
    return out;
  }
}

class SymmetricState {
  init(name) {
    const n = encoder.encode(name);
    this.h = new Uint8Array(KEY_LEN);
    this.h.set(n);
    this.ck = Uint8Array.from(this.h);
    this.cs = new CipherState(null);
  }
  async mixKey(ikm) {
    const [ck, k] = await hkdf(this.ck, ikm, 2);
    this.ck = ck;
    this.cs = new CipherState(k);
  }
  async mixHash(data) {
    this.h = await sha256(concat(this.h, data));
  }
  async mixKeyAndHash(ikm) {
    const [ck, th, k] = await hkdf(this.ck, ikm, 3);
    this.ck = ck;
    await this.mixHash(th);
    this.cs = new CipherState(k);
  }
  async encryptAndHash(plaintext) {
    const out = await this.cs.encrypt(this.h, plaintext);
    await this.mixHash(out);
    return out;
  }
  async decryptAndHash(ciphertext) {
    const out = await this.cs.decrypt(this.h, ciphertext);
    await this.mixHash(ciphertext);
    return out;
  }
  async split() {
    const [a, b] = await hkdf(this.ck, new Uint8Array(0), 2);
    return [new CipherState(a), new CipherState(b)];
  }
}

export class Initiator {
  static async create({ staticKey, remoteStatic, prologue, psk = null, ephemeral = null }) {
    if (psk && psk.length !== KEY_LEN) throw new Error("relay: a pre-shared key must be 32 bytes");
    const h = new Initiator();
    h.s = staticKey;
    h.rs = remoteStatic;
    h.psk = psk;
    h.e = ephemeral;
    h.ss = new SymmetricState();
    h.ss.init(psk ? PROTOCOL_IKPSK2 : PROTOCOL_IK);
    await h.ss.mixHash(prologue);
    await h.ss.mixHash(remoteStatic);
    h.step = 0;
    return h;
  }
  async writeMessage(payload) {
    if (this.step !== 0) throw new Error("relay: a handshake message out of order");
    if (!this.e) this.e = await generateStatic(false);
    const ePub = await publicBytes(this.e);
    await this.ss.mixHash(ePub);
    if (this.psk) await this.ss.mixKey(ePub);
    const rs = await importPublic(this.rs);
    await this.ss.mixKey(await dh(this.e, rs));
    const sPub = await publicBytes(this.s);
    const encS = await this.ss.encryptAndHash(sPub);
    await this.ss.mixKey(await dh(this.s, rs));
    const p = await this.ss.encryptAndHash(payload);
    this.step = 1;
    return concat(ePub, encS, p);
  }
  async readMessage(msg) {
    if (this.step !== 1) throw new Error("relay: a handshake message out of order");
    if (msg.length < KEY_LEN + TAG_LEN) throw new DecryptError();
    const reRaw = msg.slice(0, KEY_LEN);
    await this.ss.mixHash(reRaw);
    if (this.psk) await this.ss.mixKey(reRaw);
    const re = await importPublic(reRaw);
    await this.ss.mixKey(await dh(this.e, re));
    await this.ss.mixKey(await dh(this.s, re));
    if (this.psk) await this.ss.mixKeyAndHash(this.psk);
    const p = await this.ss.decryptAndHash(msg.slice(KEY_LEN));
    const [send, recv] = await this.ss.split();
    this.send = send;
    this.recv = recv;
    this.step = 2;
    return p;
  }
  handshakeHash() {
    return Uint8Array.from(this.ss.h);
  }
}

export class Responder {
  static async create({ staticKey, prologue, psk = null, ephemeral = null }) {
    const h = new Responder();
    h.s = staticKey;
    h.psk = psk;
    h.e = ephemeral;
    h.ss = new SymmetricState();
    h.ss.init(psk ? PROTOCOL_IKPSK2 : PROTOCOL_IK);
    await h.ss.mixHash(prologue);
    await h.ss.mixHash(await publicBytes(staticKey));
    h.step = 0;
    return h;
  }
  async readMessage(msg) {
    if (this.step !== 0) throw new Error("relay: a handshake message out of order");
    if (msg.length < KEY_LEN + KEY_LEN + TAG_LEN) throw new DecryptError();
    const reRaw = msg.slice(0, KEY_LEN);
    await this.ss.mixHash(reRaw);
    if (this.psk) await this.ss.mixKey(reRaw);
    this.re = await importPublic(reRaw);
    await this.ss.mixKey(await dh(this.s, this.re));
    const rsRaw = await this.ss.decryptAndHash(msg.slice(KEY_LEN, KEY_LEN * 2 + TAG_LEN));
    this.rs = await importPublic(rsRaw);
    this.rsRaw = rsRaw;
    await this.ss.mixKey(await dh(this.s, this.rs));
    const p = await this.ss.decryptAndHash(msg.slice(KEY_LEN * 2 + TAG_LEN));
    this.step = 1;
    return p;
  }
  async writeMessage(payload) {
    if (this.step !== 1) throw new Error("relay: a handshake message out of order");
    if (!this.e) this.e = await generateStatic(false);
    const ePub = await publicBytes(this.e);
    await this.ss.mixHash(ePub);
    if (this.psk) await this.ss.mixKey(ePub);
    await this.ss.mixKey(await dh(this.e, this.re));
    await this.ss.mixKey(await dh(this.e, this.rs));
    if (this.psk) await this.ss.mixKeyAndHash(this.psk);
    const p = await this.ss.encryptAndHash(payload);
    const [a, b] = await this.ss.split();
    this.send = b;
    this.recv = a;
    this.step = 2;
    return concat(ePub, p);
  }
  handshakeHash() {
    return Uint8Array.from(this.ss.h);
  }
}
