import { Initiator, importPublic } from "./noise.js";
import { b64url, comparisonCode, message, pad, prologue, unpad } from "./wire.js";
import { createOptions, credentialJSON, getOptions } from "./webauthn.js";

export const SUBPROTOCOL = "looptender-relay.v1";
export const TOKEN_PREFIX = "lt-token.";

export class Channel {
  static async start({ staticKey, deviceStatic, relayAddr, deviceID, psk = null }) {
    const c = new Channel();
    await importPublic(deviceStatic);
    c.hs = await Initiator.create({ staticKey, remoteStatic: deviceStatic, prologue: prologue(relayAddr, deviceID), psk });
    return c;
  }
  async first() {
    return this.hs.writeMessage(new Uint8Array(0));
  }
  async second(reply) {
    await this.hs.readMessage(reply);
  }
  handshakeHash() {
    return this.hs.handshakeHash();
  }
  async seal(m) {
    return this.hs.send.encrypt(new Uint8Array(0), pad(m));
  }
  async open(frame) {
    return unpad(await this.hs.recv.decrypt(new Uint8Array(0), frame));
  }
}

export function subprotocols(token) {
  return [SUBPROTOCOL, TOKEN_PREFIX + b64url(token)];
}

export async function pairOver(exchange, { channel, credentials, connectToken }) {
  await channel.second(await exchange(await channel.first()));
  const opts = await channel.open(await exchange(await channel.seal(message("pair-begin"))));
  const created = await credentials.create(createOptions(opts.body));
  const finish = message("pair-finish", { token: b64url(connectToken), body: credentialJSON(created) });
  const done = await channel.open(await exchange(await channel.seal(finish)));
  if (done.outcome !== "awaiting-code") throw new Error("relay: the device did not accept the passkey");
  return comparisonCode(channel.handshakeHash());
}

export async function confirmOver(exchange, { channel, credentials, loop, action, digest, review }) {
  const opts = await channel.open(await exchange(await channel.seal(message("prepare", { loop, action, digest }))));
  await review();
  const assertion = await credentials.get(getOptions(opts.body));
  const confirm = message("confirm", { loop, action, challenge: opts.challenge, body: credentialJSON(assertion) });
  return channel.open(await exchange(await channel.seal(confirm)));
}
