import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { CipherState, Initiator, MAX_NONCE, Responder, importPrivate } from "../noise.js";

const hex = (s) => Uint8Array.from(Buffer.from(s, "hex"));
const vectors = JSON.parse(readFileSync(new URL("../../../internal/relay/testdata/noise-vectors.json", import.meta.url))).vectors;

for (const v of vectors) {
  test(`${v.protocol_name} matches the published vector`, async () => {
    const psk = v.init_psks && v.init_psks.length ? hex(v.init_psks[0]) : null;
    const ini = await Initiator.create({ staticKey: await importPrivate(hex(v.init_static)), remoteStatic: hex(v.init_remote_static), prologue: hex(v.init_prologue), psk, ephemeral: await importPrivate(hex(v.init_ephemeral)) });
    const res = await Responder.create({ staticKey: await importPrivate(hex(v.resp_static)), prologue: hex(v.resp_prologue), psk, ephemeral: await importPrivate(hex(v.resp_ephemeral)) });
    const m1 = await ini.writeMessage(hex(v.messages[0].payload));
    assert.equal(Buffer.from(m1).toString("hex"), v.messages[0].ciphertext);
    assert.equal(Buffer.from(await res.readMessage(m1)).toString("hex"), v.messages[0].payload);
    const m2 = await res.writeMessage(hex(v.messages[1].payload));
    assert.equal(Buffer.from(m2).toString("hex"), v.messages[1].ciphertext);
    assert.equal(Buffer.from(await ini.readMessage(m2)).toString("hex"), v.messages[1].payload);
    assert.equal(Buffer.from(ini.handshakeHash()).toString("hex"), v.handshake_hash);
    assert.equal(Buffer.from(res.handshakeHash()).toString("hex"), v.handshake_hash);
    for (const [i, m] of v.messages.slice(2).entries()) {
      const [w, r] = i % 2 === 0 ? [ini.send, res.recv] : [res.send, ini.recv];
      const ct = await w.encrypt(new Uint8Array(0), hex(m.payload));
      assert.equal(Buffer.from(ct).toString("hex"), m.ciphertext);
      assert.equal(Buffer.from(await r.decrypt(new Uint8Array(0), ct)).toString("hex"), m.payload);
    }
  });
}

test("a tampered frame does not decrypt and does not advance the nonce", async () => {
  const v = vectors[0];
  const ini = await Initiator.create({ staticKey: await importPrivate(hex(v.init_static)), remoteStatic: hex(v.init_remote_static), prologue: hex(v.init_prologue) });
  const res = await Responder.create({ staticKey: await importPrivate(hex(v.resp_static)), prologue: hex(v.resp_prologue) });
  await res.readMessage(await ini.writeMessage(new Uint8Array(0)));
  await ini.readMessage(await res.writeMessage(new Uint8Array(0)));
  const ct = await ini.send.encrypt(new Uint8Array(0), Uint8Array.of(1, 2, 3));
  const bad = Uint8Array.from(ct);
  bad[0] ^= 1;
  await assert.rejects(res.recv.decrypt(new Uint8Array(0), bad), { name: "DecryptError" });
  assert.deepEqual([...(await res.recv.decrypt(new Uint8Array(0), ct))], [1, 2, 3]);
});

test("a cipher state refuses to reuse the last nonce", async () => {
  for (const op of ["encrypt", "decrypt"]) {
    const cs = new CipherState(new Uint8Array(32).fill(1));
    cs.n = MAX_NONCE;
    await assert.rejects(cs[op](new Uint8Array(0), new Uint8Array(32)), { name: "NonceExhaustedError" }, op);
  }
});

test("low-order keys are refused", async () => {
  const v = vectors[0];
  const zero = new Uint8Array(32);
  const ini = await Initiator.create({ staticKey: await importPrivate(hex(v.init_static)), remoteStatic: zero, prologue: hex(v.init_prologue) });
  await assert.rejects(ini.writeMessage(new Uint8Array(0)));
  const good = await Initiator.create({ staticKey: await importPrivate(hex(v.init_static)), remoteStatic: hex(v.init_remote_static), prologue: hex(v.init_prologue) });
  const m1 = await good.writeMessage(new Uint8Array(0));
  m1.set(zero, 0);
  const res = await Responder.create({ staticKey: await importPrivate(hex(v.resp_static)), prologue: hex(v.resp_prologue) });
  await assert.rejects(res.readMessage(m1));
});
