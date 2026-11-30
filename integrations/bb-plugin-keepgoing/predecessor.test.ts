import { test } from "node:test";
import assert from "node:assert/strict";
import { MAX_SOURCE_HOPS, pickPredecessor, sourceChain, type ThreadLinks } from "./predecessor.ts";
import { fixture } from "./setup-controller.test.ts";
import type { ContinuationCandidate } from "./setup-contract.ts";

const links = (map: Record<string, Partial<ThreadLinks>>) => async (id: string): Promise<ThreadLinks> => ({ parentThreadId: null, sourceThreadId: null, ...map[id] });
const candidate = (over: Partial<ContinuationCandidate>): ContinuationCandidate => ({ configPath: "/private/example/coordinator.yaml", loop: "example-coordinator", sameProject: true, controlState: "awaiting user", archived: false, ...over });

test("the source chain follows BB's Continue from links, nearest first, and is empty for a lane or a thread made by hand", async () => {
  assert.deepEqual(await sourceChain("thr_new", links({ thr_new: { sourceThreadId: "thr_mid" }, thr_mid: { sourceThreadId: "thr_old" } })), ["thr_mid", "thr_old"]);
  assert.deepEqual(await sourceChain("thr_new", links({})), [], "made by hand: no structured link");
  assert.deepEqual(await sourceChain("thr_lane", links({ thr_lane: { parentThreadId: "thr_parent", sourceThreadId: "thr_old" } })), [], "a child lane is never offered a predecessor");
  assert.deepEqual(await sourceChain("thr_a", links({ thr_a: { sourceThreadId: "thr_b" }, thr_b: { sourceThreadId: "thr_a" } })), ["thr_b"], "a cycle stops");
  const long: Record<string, Partial<ThreadLinks>> = {};
  for (let i = 0; i < 20; i++) long[`thr_${i}`] = { sourceThreadId: `thr_${i + 1}` };
  assert.equal((await sourceChain("thr_0", links(long))).length, MAX_SOURCE_HOPS);
});

test("one continuable loop on the nearest supervised source is the predecessor; two, archived or superseded ones are not", () => {
  const bound = candidate({ threadId: "thr_old", displayName: "Example Coordinator" });
  assert.deepEqual(pickPredecessor(["thr_old"], [bound, candidate({ configPath: "/private/example/other.yaml", loop: "other", threadId: "thr_other" })]),
    { configPath: bound.configPath, loop: bound.loop, displayName: "Example Coordinator", controlState: "awaiting user", threadId: "thr_old" });
  assert.equal(pickPredecessor(["thr_mid", "thr_old"], [bound])?.threadId, "thr_old", "an unsupervised middle thread is passed over");
  assert.equal(pickPredecessor(["thr_old"], [bound, candidate({ configPath: "/private/example/second.yaml", loop: "second", threadId: "thr_old" })]), undefined, "ambiguous: the person chooses");
  assert.equal(pickPredecessor(["thr_old"], [candidate({ threadId: "thr_old", archived: true })]), undefined);
  assert.equal(pickPredecessor(["thr_old"], [candidate({ threadId: "thr_old", controlState: "superseded" })]), undefined);
  assert.equal(pickPredecessor(["thr_old"], [candidate({})]), undefined, "a candidate with no bound thread never matches");
  const older = candidate({ configPath: "/private/example/older.yaml", loop: "older-loop", threadId: "thr_older" });
  assert.equal(pickPredecessor(["thr_old", "thr_older"], [older], ["thr_old"]), undefined, "a thread whose loop moved on stops the walk: an older loop is never offered past it");
  assert.equal(pickPredecessor(["thr_old", "thr_older"], [candidate({ threadId: "thr_old", archived: true }), older]), undefined, "an archived loop's thread stops it too");
  assert.equal(pickPredecessor(["thr_old"], [bound], ["thr_old"])?.loop, "example-coordinator", "a live loop beside one that moved on is still offered");
});

test("the controller answers predecessor without a loop scan when there is no source, and inspect answers it only when asked", async () => {
  const f = fixture();
  let scans = 0;
  const bound = candidate({ threadId: "thr_old" });
  f.d.predecessorScan = async () => { scans++; return { candidates: [bound], movedThreads: [] }; };
  f.d.threadLinks = links({});
  assert.deepEqual(await f.controller.predecessor("thr_example"), {});
  assert.equal(scans, 0);
  f.d.threadLinks = links({ thr_example: { sourceThreadId: "thr_old" } });
  assert.equal((await f.controller.predecessor("thr_example")).predecessor?.configPath, bound.configPath);
  scans = 0;
  const plain = await f.controller.call({ action: "inspect", threadId: "thr_example" });
  assert.equal(plain.predecessor, undefined); assert.equal(scans, 0, "an ordinary inspect does no predecessor work");
  const asked = await f.controller.call({ action: "inspect", threadId: "thr_example", predecessor: true });
  assert.equal(asked.predecessor?.loop, "example-coordinator");
  assert.deepEqual(f.calls.filter(c => c === "preview" || c === "create"), [], "nothing is previewed or created");
  f.d.threadLinks = links({ thr_example: { parentThreadId: "thr_parent", sourceThreadId: "thr_old" } });
  assert.deepEqual(await f.controller.predecessor("thr_example"), {});
});

test("continuation candidates carry the BB thread a loop is bound to, from status --json", async () => {
  const { continuationCandidatesOnHost } = await import("./setup-host.ts");
  const target = { threadId: "thr_new", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/projects/example", provider: "codex" };
  const statuses: Record<string, unknown> = {
    "/p/bb.yaml": { loop: "bb-loop", controlState: "awaiting user", primaryAgent: { adapter: "bb", bbThread: "thr_old", provider: "claude-code" } },
    "/p/other.yaml": { loop: "other-loop", controlState: "paused", primaryAgent: { adapter: "command" } },
    "/p/moved.yaml": { loop: "moved-loop", controlState: "superseded", primaryAgent: { adapter: "bb", bbThread: "thr_moved", provider: "codex" } },
  };
  const res = await continuationCandidatesOnHost({ bin: "keepgoing", target, extraPaths: Object.keys(statuses) }, undefined, async (_bin, args) =>
    args[0] === "status" ? { code: 0, data: statuses[args[args.indexOf("-c") + 1]!] } : { code: 1, data: null });
  assert.deepEqual(Object.fromEntries(res.candidates.map(c => [c.loop, c.threadId])), { "bb-loop": "thr_old", "other-loop": undefined });
  assert.deepEqual(res.movedThreads, ["thr_moved"], "a superseded loop is not a candidate, but its thread is reported as moved on");
});
