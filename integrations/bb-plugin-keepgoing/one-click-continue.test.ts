import { test } from "node:test";
import assert from "node:assert/strict";
import { fixture } from "./setup-controller.test.ts";
import type { ContinuationCandidate, SetupRecord } from "./setup-contract.ts";

// Continue existing is one reviewed action: after Create and continue,
// exactly one loop supervises. The earlier loop is paused only when it still
// supervises, as a person (no BB thread identity), and the new loop started.
const PRED = "/private/example-coordinator/looptender.yaml";
function world(controlState: string, opts: { pauseFails?: boolean; child?: boolean; declared?: boolean; missingAtCreate?: boolean; startFails?: boolean } = {}) {
  const f = fixture();
  const commands: { op: string; configPath: string; asPerson?: true; note?: string }[] = [];
  const candidate: ContinuationCandidate = { configPath: PRED, loop: "example-coordinator", displayName: "Example Coordinator", sameProject: false, controlState, archived: false, threadId: "thr_retired_example", ...(opts.declared === false ? {} : { successorThread: "thr_example" }) };
  let creating = false;
  f.d.continuationCandidates = async () => (creating && opts.missingAtCreate ? [] : [candidate]);
  f.d.threadLinks = async () => ({ parentThreadId: opts.child ? "thr_parent_example" : null, sourceThreadId: null });
  const baseCommand = f.d.command;
  f.d.command = async (bin: string, record: SetupRecord, op: "status" | "doctor" | "start" | "pause", json?: true, signal?: AbortSignal, asPerson?: true, note?: string) => {
    if (record.configPath === PRED) {
      commands.push({ op, configPath: record.configPath, ...(asPerson ? { asPerson } : {}), ...(note ? { note } : {}) });
      if (op === "pause") { if (opts.pauseFails) return { code: 1, data: null }; candidate.controlState = "paused"; return { code: 0, data: null }; }
    } else {
      commands.push({ op, configPath: record.configPath });
      if (op === "start" && opts.startFails) return { code: 1, data: null };
    }
    return baseCommand(bin, record, op as "status" | "doctor" | "start", json, signal);
  };
  const preview = () => f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task", succeeds: PRED });
  const create = (ticket?: string) => { creating = true; return f.controller.call({ action: "create", threadId: "thr_example", ticket, task: "Fictional private task", succeeds: PRED }); };
  return { f, commands, preview, create, candidate };
}

test("continuing a loop whose owner declared this thread its successor pauses it as a person, with a note, and starts the new loop, in that order", async () => {
  const w = world("enabled");
  const p = await w.preview();
  assert.equal(p.ok, true, p.message);
  assert.equal(p.plan?.succeeds?.held, false);
  assert.match(p.message, /This will pause Example Coordinator, which is supervising thr_retired_example, and start this loop, so one loop supervises\. Example Coordinator named this thread as its successor\./);
  assert.deepEqual(w.commands.filter(c => c.configPath === PRED), [], "the preview changes nothing");
  const created = await w.create(p.ticket);
  assert.equal(created.ok, true, created.message);
  assert.deepEqual(created.continued, { loop: "example-coordinator", predecessor: "paused", started: true });
  const pause = w.commands.findIndex(c => c.op === "pause" && c.configPath === PRED);
  const start = w.commands.findIndex(c => c.op === "start" && c.configPath !== PRED);
  assert.ok(pause >= 0 && start > pause, JSON.stringify(w.commands));
  assert.equal(w.commands[pause]!.asPerson, true, "the owner's declaration lets the pause carry no BB thread identity");
  assert.match(w.commands[pause]!.note ?? "", /^held by Create setup in the looptender BB plugin: a person continued this work in loop example-loop \(thr_example\)$/);
  assert.equal(w.commands.filter(c => c.configPath === PRED && c.op !== "pause").length, 0, "nothing else is done to the earlier loop");
  assert.match(created.message, /^Paused Example Coordinator, which was supervising thr_retired_example; it is archived after this loop's first completed check\. Background supervision started/);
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
  assert.match(created.message, /could not be paused, so this loop was not started: two loops could supervise\. Pause Example Coordinator .*then start this loop here\./);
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
    let noted: string[] = [];
    await commandOnHost({ bin: "looptender", record, operation: "pause", asPerson: true, note: "held by Create setup" }, undefined, async (_bin, args, _in, thread) => { threads.push(thread); noted = args; return { code: 0, data: null }; });
    assert.deepEqual(noted, ["pause", "--note", "held by Create setup", "-c", PRED]);
    await commandOnHost({ bin: "looptender", record, operation: "pause" }, undefined, async (_bin, _args, _in, thread) => { threads.push(thread); return { code: 0, data: null }; });
    assert.deepEqual(threads, ["", "thr_next_example"], "only the reviewed continue pauses as a person");
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("the declared-successor offer does not depend on the project: a successor in another BB project on the host is offered the loop", async () => {
  const { pickPredecessor } = await import("./predecessor.ts");
  const declaring: ContinuationCandidate = { configPath: PRED, loop: "example-coordinator", sameProject: false, project: "old-example", controlState: "awaiting user", archived: false, threadId: "thr_retired_example", successorThread: "thr_successor_example" };
  assert.equal(pickPredecessor("thr_successor_example", [], [declaring])?.via, "declared");
});

test("without the owner's declaration the pause runs as this thread, so the earlier loop's ownership decides, and a refusal starts nothing", async () => {
  const w = world("enabled", { declared: false, pauseFails: true });
  const p = await w.preview();
  assert.equal(p.plan?.succeeds?.declared, false);
  assert.match(p.message, /This will try to pause Example Coordinator, which is supervising thr_retired_example, and then start this loop\. Example Coordinator did not name this thread as its successor/);
  const created = await w.create(p.ticket);
  const pause = w.commands.find(c => c.op === "pause")!;
  assert.equal(pause.asPerson, undefined, "no person's authority without the declaration");
  assert.deepEqual(created.continued, { loop: "example-coordinator", predecessor: "not_paused", started: false });
  assert.match(created.message, /did not name this thread as its successor, and its owner rules refused the pause, so this loop was not started/);
  assert.equal(w.commands.some(c => c.op === "start"), false);
});

test("an earlier loop no longer listed at Create is treated as possibly supervising: nothing is started", async () => {
  const w = world("enabled", { missingAtCreate: true });
  const p = await w.preview();
  const created = await w.create(p.ticket);
  assert.deepEqual(created.continued, { loop: "example-coordinator", predecessor: "not_paused", started: false });
  assert.equal(w.commands.some(c => c.op === "start" || c.op === "pause"), false, "starting would risk two supervising loops");
  assert.match(created.message, /is no longer listed on this host, so whether it still supervises cannot be told, so this loop was not started/);
});

test("paused, then the start fails: the result says the earlier loop is paused and this loop must be started", async () => {
  const w = world("enabled", { startFails: true });
  const p = await w.preview();
  const created = await w.create(p.ticket);
  assert.equal(created.continued?.predecessor, "paused");
  assert.equal(created.continued?.started, false);
  assert.match(created.message, /^Paused Example Coordinator, which was supervising thr_retired_example; .* This loop was created but not started: .* Start it here once that is resolved\.$/);
});

test("across providers: an earlier loop on another provider's thread is continued the same way", async () => {
  const w = world("enabled");
  w.candidate.threadId = "thr_claude_example"; // the earlier loop runs on a claude-code thread; this thread is codex
  const p = await w.preview();
  assert.equal(p.plan?.provider, "codex");
  assert.equal(p.plan?.succeeds?.thread, "thr_claude_example");
  const created = await w.create(p.ticket);
  assert.deepEqual(created.continued, { loop: "example-coordinator", predecessor: "paused", started: true });
});
