import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { BUCKETS, RELAY_HOST, TAG_LEN, b64url, message, pad, parseFragment, unpad } from "../wire.js";

test("frames are padded to a fixed bucket and back", () => {
  for (const n of [10, 900, 3000, 12000]) {
    const m = message("hello", { reason: "x".repeat(n) });
    const p = pad(m);
    assert.ok(BUCKETS.includes(p.length + TAG_LEN));
    assert.equal(unpad(p).reason, m.reason);
  }
  assert.throws(() => pad(message("hello", { reason: "x".repeat(17000) })));
});

test("non-zero padding is refused", () => {
  const p = pad(message("hello"));
  p[p.length - 1] = 1;
  assert.throws(() => unpad(p), { name: "FrameError" });
});

test("the pairing link is parsed strictly", () => {
  const z = (n) => b64url(new Uint8Array(n));
  const good = `v=1&r=relay.example.test&d=device-a&k=${z(32)}&p=${z(32)}&t=${z(16)}`;
  const f = parseFragment("#" + good);
  assert.equal(f.deviceID, "device-a");
  assert.equal(f.psk.length, 32);
  for (const bad of [good.replace("v=1", "v=2"), good + "&x=1", good + "&v=1", good.replace(`t=${z(16)}`, `t=${z(15)}`), good.replace("r=relay.example.test", "r=relay.attacker.example.com")]) {
    assert.throws(() => parseFragment(bad), { name: "FrameError" });
  }
});

function rawFrame(json) {
  const bytes = new TextEncoder().encode(json);
  const out = new Uint8Array(BUCKETS[0] - TAG_LEN);
  new DataView(out.buffer).setUint16(0, bytes.length);
  out.set(bytes, 2);
  return out;
}

test("a frame with an unknown field, or that is not an object, is refused", () => {
  const good = JSON.stringify(message("hello"));
  assert.equal(unpad(rawFrame(good)).kind, "hello");
  for (const bad of [good.replace("{", '{"extra":1,'), "[1]", "null", "not json", '"text"']) {
    assert.throws(() => unpad(rawFrame(bad)), { name: "FrameError" }, bad);
  }
});

test("the page connects only to the relay host it was released with", () => {
  const html = readFileSync(new URL("../index.html", import.meta.url), "utf8");
  const csp = /content="([^"]+)"/.exec(html.slice(html.indexOf("Content-Security-Policy")))[1];
  const connect = csp.split(";").map((d) => d.trim()).find((d) => d.startsWith("connect-src"));
  assert.equal(connect, `connect-src wss://${RELAY_HOST}`);
});
