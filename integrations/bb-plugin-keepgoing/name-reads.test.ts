import { test } from "node:test";
import assert from "node:assert/strict";
import { readWithin } from "./name-reads.ts";

const hang = (signal: AbortSignal) => new Promise<never>((_, reject) => signal.addEventListener("abort", () => reject(new Error("aborted")), { once: true }));

test("name reads keep their order, run a few at a time and never throw", async () => {
  let running = 0, most = 0;
  const names = await readWithin([0, 1, 2, 3, 4, 5, 6, 7, 8, 9], async n => {
    most = Math.max(most, ++running);
    await new Promise(r => setTimeout(r, 5 * (10 - n)));
    running--;
    if (n === 3) throw new Error("PRIVATE failure");
    return n === 4 ? undefined : `name-${n}`;
  }, { atOnce: 3, deadlineMs: 5_000 });
  assert.deepEqual(names, ["name-0", "name-1", "name-2", undefined, undefined, "name-5", "name-6", "name-7", "name-8", "name-9"]);
  assert.equal(most, 3);
});

test("a name read that hangs costs one short deadline, is stopped, and leaves the others answered", async () => {
  const stopped: number[] = [];
  const started = Date.now();
  const names = await readWithin([0, 1, 2, 3, 4, 5], async (n, signal) => {
    if (n === 1) { signal.addEventListener("abort", () => stopped.push(n), { once: true }); return hang(signal); }
    return `name-${n}`;
  }, { atOnce: 2, deadlineMs: 60 });
  assert.deepEqual(names, ["name-0", undefined, "name-2", "name-3", "name-4", "name-5"]);
  assert.deepEqual(stopped, [1]);
  assert.ok(Date.now() - started < 2_000);
  const all = await readWithin([0, 1, 2], (_n, signal) => hang(signal), { atOnce: 1, deadlineMs: 40 });
  assert.deepEqual(all, [undefined, undefined, undefined]);
  const outer = new AbortController();
  setTimeout(() => outer.abort(), 20);
  assert.deepEqual(await readWithin([0, 1], (_n, signal) => hang(signal), { deadlineMs: 5_000, signal: outer.signal }), [undefined, undefined]);
});
