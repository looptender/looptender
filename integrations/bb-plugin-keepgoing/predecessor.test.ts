import { test } from "node:test";
import assert from "node:assert/strict";
import { MAX_SOURCE_HOPS, lineageOf, pickPredecessor, type ThreadLinks } from "./predecessor.ts";
import { fixture } from "./setup-controller.test.ts";
import type { ContinuationCandidate } from "./setup-contract.ts";

const links = (map: Record<string, Partial<ThreadLinks>>) => async (id: string): Promise<ThreadLinks> => ({ parentThreadId: null, sourceThreadId: null, ...map[id] });
const candidate = (over: Partial<ContinuationCandidate>): ContinuationCandidate => ({ configPath: "/private/example/coordinator.yaml", loop: "example-coordinator", sameProject: true, controlState: "awaiting user", archived: false, ...over });

test("the fork chain follows BB's sourceThreadId, nearest first; a lane is a child and a handoff has no chain", async () => {
  assert.deepEqual(await lineageOf("thr_new", links({ thr_new: { sourceThreadId: "thr_mid" }, thr_mid: { sourceThreadId: "thr_old" } })), { child: false, chain: ["thr_mid", "thr_old"] });
  assert.deepEqual(await lineageOf("thr_new", links({})), { child: false, chain: [] }, "a handoff or a thread made by hand: no fork link");
  assert.deepEqual(await lineageOf("thr_lane", links({ thr_lane: { parentThreadId: "thr_parent", sourceThreadId: "thr_old" } })), { child: true, chain: [] });
  assert.deepEqual((await lineageOf("thr_a", links({ thr_a: { sourceThreadId: "thr_b" }, thr_b: { sourceThreadId: "thr_a" } }))).chain, ["thr_b"], "a cycle stops");
  const long: Record<string, Partial<ThreadLinks>> = {};
  for (let i = 0; i < 20; i++) long[`thr_${i}`] = { sourceThreadId: `thr_${i + 1}` };
  assert.equal((await lineageOf("thr_0", links(long))).chain.length, MAX_SOURCE_HOPS);
});

test("exactly one held loop declaring this thread its successor is offered; zero or several, or one still supervising, are not", () => {
  const declaring = candidate({ threadId: "thr_old", successorThread: "thr_new", displayName: "Example Coordinator" });
  assert.deepEqual(pickPredecessor("thr_new", [], [declaring, candidate({ configPath: "/private/example/other.yaml", loop: "other", threadId: "thr_other" })]),
    { configPath: declaring.configPath, loop: declaring.loop, displayName: "Example Coordinator", controlState: "awaiting user", via: "declared", threadId: "thr_old" });
  assert.equal(pickPredecessor("thr_elsewhere", [], [declaring]), undefined, "a declaration names one thread only");
  assert.equal(pickPredecessor("thr_new", [], [declaring, candidate({ configPath: "/private/example/second.yaml", loop: "second", successorThread: "thr_new" })]), undefined, "two declarations: the person chooses");
  assert.equal(pickPredecessor("thr_new", [], [candidate({ successorThread: "thr_new", controlState: "enabled" })]), undefined, "a loop still supervising is not offered");
  assert.equal(pickPredecessor("thr_new", [], [candidate({ successorThread: "thr_new", archived: true })]), undefined);
  assert.equal(pickPredecessor("thr_new", [], [candidate({ successorThread: "thr_new", controlState: "superseded" })]), undefined);
  assert.equal(pickPredecessor("thr_new", [], [candidate({ successorThread: "thr_new" })])?.threadId, undefined, "a loop not bound to a BB thread is offered without a link");
  const forked = candidate({ configPath: "/private/example/forked.yaml", loop: "forked-loop", threadId: "thr_old" });
  assert.equal(pickPredecessor("thr_new", ["thr_old"], [declaring, forked])?.loop, "example-coordinator", "a declaration decides before the fork chain");
  assert.equal(pickPredecessor("thr_new", ["thr_old"], [declaring, candidate({ configPath: "/private/example/second.yaml", loop: "second", successorThread: "thr_new" }), forked]), undefined, "ambiguous declarations do not fall back to the fork");
  const astral = "🚀".repeat(70);
  assert.equal(pickPredecessor("thr_new", [], [candidate({ threadId: "thr_old", successorThread: "thr_new", displayName: astral })])?.displayName, astral);
});

test("on a fork, one continuable loop on the nearest supervised source is the predecessor; two, archived or superseded ones are not", () => {
  const bound = candidate({ threadId: "thr_old", displayName: "Example Coordinator" });
  assert.deepEqual(pickPredecessor("thr_new", ["thr_old"], [bound, candidate({ configPath: "/private/example/other.yaml", loop: "other", threadId: "thr_other" })]),
    { configPath: bound.configPath, loop: bound.loop, displayName: "Example Coordinator", controlState: "awaiting user", via: "fork", threadId: "thr_old" });
  assert.equal(pickPredecessor("thr_new", ["thr_mid", "thr_old"], [bound])?.threadId, "thr_old", "an unsupervised middle thread is passed over");
  assert.equal(pickPredecessor("thr_new", ["thr_old"], [bound, candidate({ configPath: "/private/example/second.yaml", loop: "second", threadId: "thr_old" })]), undefined, "ambiguous: the person chooses");
  assert.equal(pickPredecessor("thr_new", ["thr_old"], [candidate({ threadId: "thr_old", archived: true })]), undefined);
  assert.equal(pickPredecessor("thr_new", ["thr_old"], [candidate({ threadId: "thr_old", controlState: "superseded" })]), undefined);
  assert.equal(pickPredecessor("thr_new", ["thr_old"], [candidate({})]), undefined, "a candidate with no bound thread never matches");
  const older = candidate({ configPath: "/private/example/older.yaml", loop: "older-loop", threadId: "thr_older" });
  assert.equal(pickPredecessor("thr_new", ["thr_old", "thr_older"], [older], ["thr_old"]), undefined, "a thread whose loop moved on stops the walk: an older loop is never offered past it");
  assert.equal(pickPredecessor("thr_new", ["thr_old", "thr_older"], [candidate({ threadId: "thr_old", archived: true }), older]), undefined, "an archived loop's thread stops it too");
  assert.equal(pickPredecessor("thr_new", ["thr_old"], [bound], ["thr_old"])?.loop, "example-coordinator", "a live loop beside one that moved on is still offered");
});

test("the controller never scans for a child lane, finds a declaration on a handoff thread, shares a recent scan, and inspect answers only when asked", async () => {
  const f = fixture();
  let scans = 0;
  const declaring = candidate({ threadId: "thr_old", successorThread: "thr_example" });
  f.d.predecessorScan = async () => { scans++; return { candidates: [declaring], movedThreads: [] }; };
  f.d.threadLinks = links({ thr_example: { parentThreadId: "thr_parent" } });
  assert.deepEqual(await f.controller.predecessor("thr_example"), {});
  assert.equal(scans, 0, "a child lane is answered without a scan");
  f.d.threadLinks = links({});
  assert.equal((await f.controller.predecessor("thr_example")).predecessor?.via, "declared", "a handoff thread with no fork link is found by the declaration");
  await f.controller.predecessor("thr_example");
  assert.equal(scans, 1, "banners share a scan made seconds ago");
  scans = 0;
  const plain = await f.controller.call({ action: "inspect", threadId: "thr_example" });
  assert.equal(plain.predecessor, undefined); assert.equal(plain.predecessorChecked, undefined); assert.equal(scans, 0, "an ordinary inspect does no predecessor work");
  const asked = await f.controller.call({ action: "inspect", threadId: "thr_example", predecessor: true });
  assert.equal(asked.predecessor?.loop, "example-coordinator"); assert.equal(asked.predecessorChecked, true);
  assert.equal(scans, 1, "the form's own check is always fresh");
  f.d.predecessorScan = async () => { throw new Error("host unreachable"); };
  const failed = await f.controller.call({ action: "inspect", threadId: "thr_example", predecessor: true });
  assert.equal(failed.predecessor, undefined); assert.equal(failed.predecessorChecked, false, "a failed check is reported as unconfirmed, not as gone");
  assert.deepEqual(f.calls.filter(c => c === "preview" || c === "create"), [], "nothing is previewed or created");
});

test("continuation candidates carry the bound BB thread and a declared successor thread, from status --json", async () => {
  const { continuationCandidatesOnHost } = await import("./setup-host.ts");
  const target = { threadId: "thr_new", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/projects/example", provider: "codex" };
  const statuses: Record<string, unknown> = {
    "/p/bb.yaml": { loop: "bb-loop", controlState: "awaiting user", primaryAgent: { adapter: "bb", bbThread: "thr_old", provider: "claude-code" }, successorThread: { thread: "thr_new", by: "person", declaredAt: "2026-01-01T00:00:00Z" } },
    "/p/other.yaml": { loop: "other-loop", controlState: "paused", primaryAgent: { adapter: "command" }, successorThread: { thread: "Continue from @thread:thr_new" } },
    "/p/moved.yaml": { loop: "moved-loop", controlState: "superseded", primaryAgent: { adapter: "bb", bbThread: "thr_moved", provider: "codex" } },
    "/p/overtaken.yaml": { loop: "overtaken-loop", controlState: "awaiting user", successorThread: { thread: "thr_new", superseded: "a successor loop has been declared for this loop" } },
    "/p/unavailable.yaml": { loop: "unavailable-loop", controlState: "awaiting user", successorThread: { unavailable: "successor-thread.json could not be read" } },
  };
  const res = await continuationCandidatesOnHost({ bin: "keepgoing", target, extraPaths: Object.keys(statuses) }, undefined, async (_bin, args) =>
    args[0] === "status" ? { code: 0, data: statuses[args[args.indexOf("-c") + 1]!] } : { code: 1, data: null });
  assert.deepEqual(Object.fromEntries(res.candidates.map(c => [c.loop, [c.threadId, c.successorThread]])), { "bb-loop": ["thr_old", "thr_new"], "other-loop": [undefined, undefined], "overtaken-loop": [undefined, undefined], "unavailable-loop": [undefined, undefined] }, "only a current thread ID is taken as a declaration; an overtaken or unreadable one declares nothing");
  assert.deepEqual(res.movedThreads, ["thr_moved"], "a superseded loop is not a candidate, but its thread is reported as moved on");
});
