import { test } from "node:test";
import assert from "node:assert/strict";
import { fixture } from "./setup-controller.test.ts";
import type { ContinuationCandidate, SetupRecord } from "./setup-contract.ts";

// Continue existing is one reviewed action: after Create and continue,
// exactly one loop supervises. The earlier loop is paused only when it still
// supervises, as a person (no BB thread identity), and the new loop started.
const PRED = "/private/example-coordinator/looptender.yaml";
function world(controlState: string, opts: { pauseFails?: boolean; child?: boolean } = {}) {
  const f = fixture();
  const commands: { op: string; configPath: string; asPerson?: true }[] = [];
  const candidate: ContinuationCandidate = { configPath: PRED, loop: "example-coordinator", displayName: "Example Coordinator", sameProject: false, controlState, archived: false, threadId: "thr_retired_example" };
  f.d.continuationCandidates = async () => [candidate];
  f.d.threadLinks = async () => ({ parentThreadId: opts.child ? "thr_parent_example" : null, sourceThreadId: null });
  const baseCommand = f.d.command;
  f.d.command = async (bin: string, record: SetupRecord, op: "status" | "doctor" | "start" | "pause", json?: true, signal?: AbortSignal, asPerson?: true) => {
    if (record.configPath === PRED) {
      commands.push({ op, configPath: record.configPath, ...(asPerson ? { asPerson } : {}) });
      if (op === "pause") { if (opts.pauseFails) return { code: 1, data: null }; candidate.controlState = "paused"; return { code: 0, data: null }; }
    } else commands.push({ op, configPath: record.configPath });
    return baseCommand(bin, record, op as "status" | "doctor" | "start", json, signal);
  };
  const preview = () => f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task", succeeds: PRED });
  const create = (ticket?: string) => f.controller.call({ action: "create", threadId: "thr_example", ticket, task: "Fictional private task", succeeds: PRED });
  return { f, commands, preview, create, candidate };
}

test("continuing a loop that still supervises pauses it as a person and starts the new loop, in that order", async () => {
  const w = world("enabled");
  const p = await w.preview();
  assert.equal(p.ok, true, p.message);
  assert.equal(p.plan?.succeeds?.held, false);
  assert.match(p.message, /pauses Example Coordinator \(it still supervises\), and starts this loop, so one loop supervises\. Nothing is resumed or cleared\./);
  assert.deepEqual(w.commands.filter(c => c.configPath === PRED), [], "the preview changes nothing");
  const created = await w.create(p.ticket);
  assert.equal(created.ok, true, created.message);
  assert.deepEqual(created.continued, { loop: "example-coordinator", predecessor: "paused", started: true });
  const pause = w.commands.findIndex(c => c.op === "pause" && c.configPath === PRED);
  const start = w.commands.findIndex(c => c.op === "start" && c.configPath !== PRED);
  assert.ok(pause >= 0 && start > pause, JSON.stringify(w.commands));
  assert.equal(w.commands[pause]!.asPerson, true, "the pause carries no BB thread identity");
  assert.equal(w.commands.filter(c => c.configPath === PRED && c.op !== "pause").length, 0, "nothing else is done to the earlier loop");
  assert.match(created.message, /^Example Coordinator was paused; it is archived after this loop's first completed check\. Background supervision started/);
});

test("an earlier loop that is already held is left exactly as it is", async () => {
  for (const state of ["paused", "awaiting user", "stop requested", "completed", "disabled"]) {
    const w = world(state);
    const p = await w.preview();
    assert.equal(p.plan?.succeeds?.held, true, state);
    const created = await w.create(p.ticket);
    assert.deepEqual(created.continued, { loop: "example-coordinator", predecessor: "held", started: true }, state);
    assert.deepEqual(w.commands.filter(c => c.configPath === PRED), [], `${state}: no control change, so a succession declared on a held loop is not cancelled`);
  }
});

test("when the earlier loop cannot be paused, the new loop is created but not started, and the result says what to do", async () => {
  const w = world("enabled", { pauseFails: true });
  const p = await w.preview();
  const created = await w.create(p.ticket);
  assert.deepEqual(created.continued, { loop: "example-coordinator", predecessor: "not_paused", started: false });
  assert.equal(w.commands.some(c => c.op === "start"), false, "never two supervising loops");
  assert.match(created.message, /could not be paused, so this loop was not started: two loops would supervise\. Pause Example Coordinator .*then start this loop here\./);
  assert.ok(created.record, "the setup itself was saved");
});

test("continuing is refused on a child lane, and repositories are bound to the preview", async () => {
  const lane = world("enabled", { child: true });
  const refused = await lane.preview();
  assert.equal(refused.ok, false); assert.match(refused.message, /child lane/);
  const w = world("enabled");
  const seen: (string[] | undefined)[] = [];
  const baseInit = w.f.d.init;
  w.f.d.init = async (...args: Parameters<typeof baseInit>) => { seen.push(args[10]); return baseInit(...args); };
  const p = await w.f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task", succeeds: PRED, repositories: ["/projects/example", "/projects/old-example"] });
  assert.equal(p.ok, true, p.message);
  assert.deepEqual(seen.at(-1), ["/projects/example", "/projects/old-example"]);
  const changed = await w.f.controller.call({ action: "create", threadId: "thr_example", ticket: p.ticket, task: "Fictional private task", succeeds: PRED, repositories: ["/projects/example"] });
  assert.equal(changed.ok, false, "a different list than previewed is refused");
  const without = await w.f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task", repositories: ["/projects/example"] });
  assert.equal(without.ok, false); assert.match(without.message, /only when continuing/);
});

test("on the host: chosen repositories are passed and must come back as asked; the earlier loop's pause runs without BB_THREAD_ID", async () => {
  const { mkdtemp, realpath, rm } = await import("node:fs/promises");
  const { tmpdir } = await import("node:os");
  const { join } = await import("node:path");
  const { setupOnHost, commandOnHost } = await import("./setup-host.ts");
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-continue-host-")));
  try {
    const target = { threadId: "thr_next_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: root, provider: "codex" };
    const reply = (repos: string[]) => ({ schemaVersion: 1, outcome: "preview", loop: "example-next", project: root, configPath: join(root, "outside", "looptender.yaml"), stateDir: join(root, "outside", "state"), primary: { agent: { adapter: "bb", bbThread: target.threadId, provider: target.provider } }, fallbacks: [], limits: { wakeEvery: "1h", interval: "5m", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3, failoverOn: [] }, repositories: repos.map(path => ({ path, inProject: path === root, from: "flag" })) });
    let seen: string[] = [];
    const answer = (repos: string[]) => async (_bin: string, args: string[]) => { seen = args; return { code: 0, data: reply(repos) }; };
    const asked = [root, "/projects/old-example"];
    const r = await setupOnHost({ bin: "looptender", target, name: "example-next", task: "Continue example", dryRun: true, succeeds: PRED, repositories: asked }, undefined, answer(asked));
    assert.ok("plan" in r && r.plan.repositories?.length === 2);
    assert.deepEqual(seen.filter((_, i) => seen[i - 1] === "--repository"), asked);
    await assert.rejects(setupOnHost({ bin: "looptender", target, name: "example-next", task: "Continue example", dryRun: true, succeeds: PRED, repositories: asked }, undefined, answer([root])), /did not report the repositories/);
    const threads: string[] = [];
    const record = { ...target, id: "rec_example", configPath: PRED, loop: "example-coordinator" };
    await commandOnHost({ bin: "looptender", record, operation: "pause", asPerson: true }, undefined, async (_bin, _args, _in, thread) => { threads.push(thread); return { code: 0, data: null }; });
    await commandOnHost({ bin: "looptender", record, operation: "pause" }, undefined, async (_bin, _args, _in, thread) => { threads.push(thread); return { code: 0, data: null }; });
    assert.deepEqual(threads, ["", "thr_next_example"], "only the reviewed continue pauses as a person");
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("the declared-successor offer does not depend on the project: a successor in another BB project on the host is offered the loop", async () => {
  const { pickPredecessor } = await import("./predecessor.ts");
  const declaring: ContinuationCandidate = { configPath: PRED, loop: "example-coordinator", sameProject: false, project: "old-example", controlState: "awaiting user", archived: false, threadId: "thr_retired_example", successorThread: "thr_successor_example" };
  assert.equal(pickPredecessor("thr_successor_example", [], [declaring])?.via, "declared");
});
