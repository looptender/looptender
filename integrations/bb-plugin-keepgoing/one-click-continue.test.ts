import { test } from "node:test";
import assert from "node:assert/strict";
import { fixture } from "./setup-controller.test.ts";
import type { ContinuationCandidate, SetupRecord } from "./setup-contract.ts";

// Continue existing is one reviewed action, offered only when it leaves one
// supervising loop: the succession guard (init's dry run) allows it and the
// earlier loop is not supervising. Create then creates and starts the new
// loop, and never changes the earlier loop.
const PRED = "/private/example-coordinator/looptender.yaml";
function world(controlState: string, opts: { child?: boolean; missingAtCreate?: boolean; supervisingAtCreate?: boolean; startFails?: boolean; guardHold?: string } = {}) {
  const f = fixture();
  const commands: { op: string; configPath: string }[] = [];
  const candidate: ContinuationCandidate = { configPath: PRED, loop: "example-coordinator", displayName: "Example Coordinator", sameProject: false, controlState, archived: false, threadId: "thr_retired_example" };
  let creating = false;
  f.d.continuationCandidates = async () => {
    if (creating && opts.missingAtCreate) return [];
    if (creating && opts.supervisingAtCreate) return [{ ...candidate, controlState: "enabled" }];
    return [candidate];
  };
  f.d.threadLinks = async () => ({ parentThreadId: opts.child ? "thr_parent_example" : null, sourceThreadId: null });
  if (opts.guardHold) {
    const baseInit = f.d.init;
    f.d.init = async (...args: Parameters<typeof baseInit>) => (args[6]?.succeeds ? { refused: { code: "predecessor_held", otherLoop: "example-coordinator", successionHold: opts.guardHold } as never } : baseInit(...args));
  }
  const baseCommand = f.d.command;
  f.d.command = async (bin: string, record: SetupRecord, op: "status" | "doctor" | "start", json?: true) => {
    commands.push({ op, configPath: record.configPath });
    if (op === "start" && opts.startFails) return { code: 1, data: null };
    return baseCommand(bin, record, op, json);
  };
  // The app form's marker (app-form.ts), as the Continue form sends it.
  const preview = () => f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task", succeeds: PRED, appForm: { form: "continue" } });
  const create = (ticket?: string) => { creating = true; return f.controller.call({ action: "create", threadId: "thr_example", ticket, task: "Fictional private task", succeeds: PRED, appForm: { form: "continue", ...(ticket ? { ticket } : {}) } }); };
  return { f, commands, preview, create, candidate };
}

test("an earlier loop that holds itself with its own await-user is continued in one click: create and start, and the earlier loop is never changed", async () => {
  const w = world("awaiting user");
  const p = await w.preview();
  assert.equal(p.ok, true, p.message);
  assert.ok(p.ticket, "Create is offered");
  assert.match(p.message, /Create continues Example Coordinator, which holds itself and is left as it is, and starts this loop, so one loop supervises\./);
  const created = await w.create(p.ticket);
  assert.equal(created.ok, true, created.message);
  assert.deepEqual(created.continued, { loop: "example-coordinator", started: true });
  assert.ok(w.commands.some(c => c.op === "start" && c.configPath !== PRED));
  assert.deepEqual(w.commands.filter(c => c.configPath === PRED), [], "nothing is run on the earlier loop");
  assert.match(created.message, /Background supervision started.* Example Coordinator is left as it is and is archived after this loop's first completed check\.$/);
});

test("an earlier loop still supervising: the preview offers no Create and says what makes it available", async () => {
  const w = world("enabled");
  const p = await w.preview();
  assert.equal(p.ok, true);
  assert.equal(p.ticket, undefined, "no Create");
  assert.match(p.message, /^Create is not offered yet: Example Coordinator is still supervising thr_retired_example, and continuing it now would leave two supervising loops\. To continue here, Example Coordinator's coordinator holds itself from its own thread: looptender successor -c "\/private\/example-coordinator\/looptender\.yaml" --thread thr_example, then looptender await-user -c "\/private\/example-coordinator\/looptender\.yaml" --note "handed to the new thread"\. Then preview again\.$/);
  assert.deepEqual(w.commands.filter(c => c.configPath === PRED), []);
});

test("a hold the guard refuses: no Create, and the guard's own reason and remedy", async () => {
  for (const [hold, want] of [
    ["paused", /it is paused, which only a person's resume clears\. .*A coordinator that hands its work on holds its own loop with await-user from its own thread, not with pause/],
    ["awaiting_person", /holds its own loop with await-user from its own thread/],
    ["pending_transfer", /Settle the transfer of loop example-coordinator first\./],
    ["restricted", /Resolve it on loop example-coordinator/],
  ] as const) {
    const w = world("paused", { guardHold: hold });
    const p = await w.preview();
    assert.equal(p.ok, false, hold); assert.equal(p.ticket, undefined, hold);
    assert.equal((p.refused as { code: string } | undefined)?.code, "predecessor_held", hold);
    assert.match(p.message, want, hold);
    assert.match(p.message, /--accept-predecessor-hold; it is not offered here\.$/, hold);
  }
});

test("at Create the earlier loop is checked again: missing, or supervising again, starts nothing", async () => {
  for (const [opts, want] of [
    [{ missingAtCreate: true }, /Example Coordinator is no longer listed on this host, so whether it still supervises cannot be told, so this loop was not started: two loops could supervise\./],
    [{ supervisingAtCreate: true }, /Example Coordinator is supervising thr_retired_example again, so this loop was not started: two loops could supervise\. To continue here, .*looptender await-user -c ".*" --note "handed to the new thread"\. Then start this loop here\./],
  ] as const) {
    const w = world("awaiting user", opts);
    const p = await w.preview();
    const created = await w.create(p.ticket);
    assert.deepEqual(created.continued, { loop: "example-coordinator", started: false });
    assert.equal(w.commands.some(c => c.op === "start"), false, "starting would risk two supervising loops");
    assert.ok(created.record, "the setup itself was saved");
    assert.match(created.message, want);
  }
});

test("created, then the start fails: the result says so and what is left", async () => {
  const w = world("awaiting user", { startFails: true });
  const p = await w.preview();
  const created = await w.create(p.ticket);
  assert.deepEqual(created.continued, { loop: "example-coordinator", started: false });
  assert.equal(created.ok, true, "the setup was created");
  assert.match(created.message, /^This loop was created but not started: .* Start it here once that is resolved\. Example Coordinator is left as it is/);
});

test("across providers: an earlier loop on another provider's thread is continued the same way", async () => {
  const w = world("awaiting user");
  w.candidate.threadId = "thr_claude_example"; // the earlier loop runs on a claude-code thread; this thread is codex
  const p = await w.preview();
  assert.equal(p.plan?.provider, "codex");
  assert.equal(p.plan?.succeeds?.thread, "thr_claude_example");
  const created = await w.create(p.ticket);
  assert.deepEqual(created.continued, { loop: "example-coordinator", started: true });
});

test("continuing is refused on a child lane, and repositories are bound to the preview", async () => {
  const lane = world("awaiting user", { child: true });
  const refused = await lane.preview();
  assert.equal(refused.ok, false); assert.match(refused.message, /child lane/);
  const w = world("awaiting user");
  const seen: (string[] | undefined)[] = [];
  const baseInit = w.f.d.init;
  w.f.d.init = async (...args: Parameters<typeof baseInit>) => { seen.push(args[6]?.repositories); return baseInit(...args); };
  const p = await w.f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task", succeeds: PRED, repositories: ["/projects/example", "/projects/old-example"], appForm: { form: "continue" } });
  assert.equal(p.ok, true, p.message);
  assert.deepEqual(seen.at(-1), ["/projects/example", "/projects/old-example"]);
  const changed = await w.f.controller.call({ action: "create", threadId: "thr_example", ticket: p.ticket, task: "Fictional private task", succeeds: PRED, repositories: ["/projects/example"], appForm: { form: "continue", ticket: p.ticket! } });
  assert.equal(changed.ok, false, "a different list than previewed is refused");
  const without = await w.f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task", repositories: ["/projects/example"] });
  assert.equal(without.ok, false); assert.match(without.message, /only when continuing/);
});

test("on the host: chosen repositories are passed and must come back as asked", async () => {
  const { mkdtemp, realpath, rm } = await import("node:fs/promises");
  const { tmpdir } = await import("node:os");
  const { join } = await import("node:path");
  const { setupOnHost } = await import("./setup-host.ts");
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
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("the declared-successor offer does not depend on the project: a successor in another BB project on the host is offered the loop", async () => {
  const { pickPredecessor } = await import("./predecessor.ts");
  const declaring: ContinuationCandidate = { configPath: PRED, loop: "example-coordinator", sameProject: false, project: "old-example", controlState: "awaiting user", archived: false, threadId: "thr_retired_example", successorThread: "thr_successor_example" };
  assert.equal(pickPredecessor("thr_successor_example", [], [declaring])?.via, "declared");
});

