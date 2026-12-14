import { test } from "node:test";
import assert from "node:assert/strict";
import { BUCKETS, TAG_LEN, b64url, message, pad, parseFragment, unpad } from "../wire.js";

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
  for (const bad of [good.replace("v=1", "v=2"), good + "&x=1", good + "&v=1", good.replace(`t=${z(16)}`, `t=${z(15)}`)]) {
    assert.throws(() => parseFragment(bad), { name: "FrameError" });
  }
});
