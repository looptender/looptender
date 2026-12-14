import { createInterface } from "node:readline";
import { generateStatic, publicBytes } from "../noise.js";
import { Channel } from "../client.js";
import { b64url, comparisonCode, fromB64url, message } from "../wire.js";

const keyPair = await generateStatic(false);
let channel;
const out = (o) => process.stdout.write(JSON.stringify(o) + "\n");

const handlers = {
  async keys() {
    return { static: b64url(await publicBytes(keyPair)) };
  },
  async start(c) {
    channel = await Channel.start({ staticKey: keyPair, deviceStatic: fromB64url(c.device), relayAddr: c.relay, deviceID: c.deviceID, psk: c.psk ? fromB64url(c.psk) : null });
    return { frame: b64url(await channel.first()) };
  },
  async second(c) {
    await channel.second(fromB64url(c.frame));
    return { code: await comparisonCode(channel.handshakeHash()) };
  },
  async seal(c) {
    return { frame: b64url(await channel.seal(message(c.kind, c.fields ?? {}))) };
  },
  async open(c) {
    return { message: await channel.open(fromB64url(c.frame)) };
  },
};

for await (const line of createInterface({ input: process.stdin })) {
  const c = JSON.parse(line);
  try {
    out(await handlers[c.cmd](c));
  } catch (e) {
    out({ error: String(e && e.message) });
  }
}
