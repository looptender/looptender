import { test } from "node:test";
import assert from "node:assert/strict";
import { createSetupController, type SetupDependencies } from "./setup-controller.ts";
import { type SetupRecord, type SetupTarget, type SetupPlan } from "./setup-contract.ts";
import { setupOnHost } from "./setup-host.ts";
import { mkdtemp, realpath, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

// Every code the CLI's succession guard gives (control.SuccessionHold),
// written out here so dropping one from the plugin fails these tests.
const guardHoldCodes = ["unavailable", "restricted", "refused", "refusal_unrecovered", "unknown_outcome", "error", "deadline", "send_limit", "no_progress", "pending_transfer", "stopped", "paused", "completed", "waiting", "awaiting_person", "hold_origin_unknown"] as const;

export function fixture() {
  const target: SetupTarget = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/projects/example", provider: "codex" };
  const plan: SetupPlan = { loop: "example-loop", project: target.project, configPath: "/private/example-loop/keepgoing.yaml", stateDir: "/private/example-loop/state", threadId: target.threadId, provider: target.provider, limits: { interval: "5m0s", wakeEvery: "1h0m0s", stallAfter: "30m0s", backoff: "10m0s", maxNudges: 3, maxReprompts: 3 } };
  let saved: SetupRecord[] = [];
  const calls: string[] = [];
  const agent = { adapter: "bb", bbThread: target.threadId, provider: target.provider };
  const state = { target: "primary", primaryAgent: agent, targetAgent: agent, controlState: "disabled", daemon: { state: "not_recorded" } };
  const doctor = { schemaVersion: 1, targetAgent: agent, checks: [{ id: "agent.primary.target", status: "ok", message: "Verified fixture target" }] };
  const exit = { doctor: 0 };
  const d: SetupDependencies = {
    target: async () => ({ ...target }), binary: async () => "keepgoing",
    records: async () => saved, save: async r => { saved = r; }, guard: async () => {},
    init: async (_bin, _target, name, task, dry) => { assert.equal(name, "example-loop"); assert.equal(task, "Fictional private task"); calls.push(dry ? "preview" : "create"); return { plan: structuredClone(plan) }; },
    command: async (_bin, record, op) => { assert.equal(record.hostId, "host_example"); calls.push(op); return { code: op === "doctor" ? exit.doctor : 0, data: op === "doctor" ? doctor : op === "status" ? state : null }; },
    changed: () => calls.push("changed"),
    standardRoutes: async () => false,
  };
  const controller = createSetupController(d);
  const preview = () => controller.call({ action: "preview", threadId: target.threadId, name: "example-loop", task: "Fictional private task" });
  const create = (ticket?: string) => controller.call({ action: "create", threadId: "thr_example", ticket, task: "Fictional private task" });
  return { controller, d, target, plan, calls, state, doctor, exit, preview, create, records: () => saved };
}

test("preview, disabled create, diagnostics, and explicit start remain separate", async () => {
  const f = fixture();
  const p = await f.preview();
  assert.equal(p.ok, true); assert.ok(p.ticket); assert.deepEqual(f.calls, ["preview"]); assert.equal(f.records().length, 0);
  assert.ok(!JSON.stringify(p).includes("Fictional private task"));
  const created = await f.create(p.ticket);
  assert.equal(created.ok, true); assert.equal(created.canStart, true); assert.equal(f.records().length, 1);
  assert.ok(!f.calls.includes("start"));
  const started = await f.controller.call({ action: "start", threadId: "thr_example" });
  assert.equal(started.ok, true); assert.equal(started.started, true); assert.equal(started.canStart, false); assert.equal(f.calls.filter(x => x === "start").length, 1);
  // A second start is declined by the re-check: ok, and explicitly not a start.
  f.state.controlState = "paused";
  const declined = await f.controller.call({ action: "start", threadId: "thr_example" });
  assert.equal(declined.ok, true); assert.notEqual(declined.started, true); assert.equal(f.calls.filter(x => x === "start").length, 1);
  assert.equal((await f.create(p.ticket)).ok, false);
});

test("loop-wide bounds given at preview are passed to every init and cannot be dropped or changed at creation", async () => {
  const f = fixture();
  const seen: unknown[] = [];
  const init = f.d.init;
  // The CLI reports the limits it was asked for, as it does.
  f.d.init = async (bin, target, name, task, dry, goal, options) => {
    const bounds = options?.bounds;
    seen.push(bounds);
    const r = await init(bin, target, name, task, dry, goal, options);
    return bounds && "plan" in r ? { plan: { ...r.plan, limits: { ...r.plan.limits, maxSends: bounds.maxSends, noProgressTimeout: `${parseInt(bounds.noProgressTimeout)}h0m0s` } } } : r;
  };
  const bounds = { maxSends: 40, noProgressTimeout: "24h" as const };
  const call = (action: "preview" | "create", ticket?: string, b?: typeof bounds) => f.controller.call({ action, threadId: "thr_example", name: "example-loop", task: "Fictional private task", ticket }, b);
  const dropped = await call("preview", undefined, bounds);
  assert.equal((await call("create", dropped.ticket)).ok, false, "a bounded preview is not created unbounded");
  const changed = await call("preview", undefined, bounds);
  assert.equal((await call("create", changed.ticket, { maxSends: 400, noProgressTimeout: "24h" })).ok, false);
  const added = await call("preview");
  assert.equal((await call("create", added.ticket, bounds)).ok, false, "an unbounded preview is not created bounded");
  assert.equal(f.records().length, 0); assert.ok(!f.calls.includes("create"));
  const kept = await call("preview", undefined, bounds);
  assert.equal((await call("create", kept.ticket, bounds)).ok, true);
  assert.deepEqual(seen.slice(-3), [bounds, bounds, bounds]); assert.equal(f.records().length, 1);
});

test("changed task, target, binary, and resolved plan invalidate a preview", async () => {
  for (const change of ["task", "target", "binary", "plan"]) {
    const f = fixture(); const p = await f.preview();
    if (change === "target") f.target.environmentId = "env_other";
    if (change === "binary") f.d.binary = async () => "other-binary";
    if (change === "plan") f.plan.configPath = "/private/other/keepgoing.yaml";
    const r = change === "task" ? await f.controller.call({ action: "create", threadId: "thr_example", ticket: p.ticket, task: "Changed task" }) : await f.create(p.ticket);
    assert.equal(r.ok, false, change); assert.ok(!f.calls.includes("create")); assert.ok(!f.calls.includes("start")); assert.equal(f.records().length, 0);
  }
});

test("concurrent creates cannot duplicate a loop or replay a preview", async () => {
  const f = fixture(); const a = await f.preview(); const b = await f.preview();
  const results = await Promise.all([f.create(a.ticket), f.create(b.ticket), f.create(a.ticket)]);
  assert.equal(results.filter(r => r.ok).length, 1); assert.equal(f.records().length, 1); assert.equal(f.calls.filter(x => x === "create").length, 1);
});

test("holds, unknown target diagnostics, responding daemon and changed config block start", async () => {
  for (const scenario of ["paused", "stop requested", "awaiting user", "completed", "unknown", "error", "responsive", "wrong target", "provider", "fallbacks", "moved"]) {
    const f = fixture(); await f.create((await f.preview()).ticket); f.calls.length = 0;
    if (["paused", "stop requested", "awaiting user", "completed"].includes(scenario)) f.state.controlState = scenario;
    if (scenario === "unknown") f.doctor.checks[0].status = "unavailable";
    if (scenario === "error") f.doctor.checks.push({ id: "config", status: "error", message: "Fixture failure" });
    if (scenario === "responsive") f.state.daemon.state = "responsive";
    if (scenario === "wrong target") f.state.targetAgent = { ...f.state.targetAgent, bbThread: "thr_other" };
    if (scenario === "provider") f.state.primaryAgent = { ...f.state.primaryAgent, provider: "other" };
    if (scenario === "fallbacks") Object.assign(f.state, { redundancy: {} });
    if (scenario === "moved") f.target.hostId = "host_other";
    const r = await f.controller.call({ action: "start", threadId: "thr_example" });
    assert.notEqual(r.canStart, true, scenario); assert.ok(!f.calls.includes("start"), scenario);
  }
});

test("failed metadata, existing-loop guard and storage errors never start or leak task errors", async () => {
  for (const stage of ["target", "guard", "save"] as const) {
    const f = fixture(); const p = await f.preview();
    f.d[stage] = async () => { throw new Error("Fictional private task"); };
    const r = await f.create(p.ticket);
    assert.equal(r.ok, false); assert.ok(!JSON.stringify(r).includes("Fictional private task")); assert.ok(!f.calls.includes("start"));
    if (stage === "save") { assert.ok(r.record?.configPath); assert.equal(f.records().length, 0); }
    else assert.ok(!f.calls.includes("create"));
  }
});

test("reload/dispose invalidates in-memory previews without retaining task content", async () => {
  const f = fixture(); const p = await f.preview(); f.controller.dispose();
  assert.equal((await f.create(p.ticket)).ok, false); assert.ok(!f.calls.includes("create"));
});

test("goal selection binds the preview and is passed through every init call", async () => {
  const f = fixture(); const choices: boolean[] = [];
  f.d.init = async (_bin, _target, _name, _task, dry, withGoal) => {
    choices.push(withGoal); f.calls.push(dry ? "preview" : "create");
    return { plan: { ...f.plan, ...(withGoal ? { withGoal: true } : {}) } };
  };
  const request = { threadId: f.target.threadId, name: "example-loop", task: "Fictional private task", withGoal: true };
  const p = await f.controller.call({ ...request, action: "preview" });
  assert.equal(p.plan?.withGoal, true);
  const changed = await f.controller.call({ ...request, action: "create", ticket: p.ticket, withGoal: false });
  assert.equal(changed.ok, false); assert.ok(!f.calls.includes("create"));
  const goal = { id: "goal_0123456789abcdef0123456789abcdef", revision: 1, state: "recorded", title: "PRIVATE TITLE" };
  Object.assign(f.state, { goal });
  const next = await f.controller.call({ ...request, action: "preview" });
  const created = await f.controller.call({ ...request, action: "create", ticket: next.ticket });
  assert.equal(created.ok, true); assert.equal(created.goal?.revision, 1); assert.equal(created.goalState, "recorded");
  assert.ok(!JSON.stringify(created).includes("PRIVATE")); assert.ok(!f.calls.includes("start"));
  assert.ok(choices.length >= 4 && choices.every(Boolean));
  Object.assign(f.state, { goalError: "PRIVATE FAILURE" });
  const held = await f.controller.call({ action: "start", threadId: f.target.threadId });
  assert.equal(held.canStart, false); assert.equal(held.goalState, "unavailable");
  assert.ok(!f.calls.includes("start")); assert.ok(!JSON.stringify(held).includes("PRIVATE"));
});

const refused = { code: "second_loop_on_session" as const, otherLoop: "other-loop" };

test("keepgoing's refusal to set up a second loop is shown in plain words with the other loop's name, and nothing is created", async () => {
  for (const at of ["preview", "create"] as const) {
    const f = fixture();
    const init = f.d.init;
    f.d.init = async (bin, target, name, task, dry, goal, options) => {
      // Refused at preview, or only when creation re-checks (another loop was enabled in between).
      if ((at === "preview" && dry) || (at === "create" && !dry)) { f.calls.push(dry ? "preview" : "create"); return { refused }; }
      return init(bin, target, name, task, dry, goal, options);
    };
    const p = await f.preview();
    const r = at === "preview" ? p : await f.create(p.ticket);
    assert.equal(r.ok, false, at); assert.deepEqual(r.refused, refused);
    assert.match(r.message, /loop other-loop is registered and enabled; current activity is unverified/);
    assert.match(r.message, /Nothing was created/);
    assert.match(r.message, /disable other-loop first, then preview and attach/);
    assert.match(r.message, /Pause or archive alone does not release this registration guard/);
    assert.equal(f.records().length, 0, `${at}: no reference is saved`);
    assert.ok(!f.calls.includes("start"), `${at}: nothing is started`);
    assert.ok(!/allow-second-loop|override|anyway/i.test(r.message), "the plugin offers no way around the refusal");
  }
});

test("keepgoing's refusal to start is shown with the other loop's name and is not retried", async () => {
  const f = fixture();
  const p = await f.preview(); await f.create(p.ticket);
  const command = f.d.command;
  f.d.command = async (bin, record, op) => op === "start"
    ? (f.calls.push("start"), { code: 1, data: { schemaVersion: 1, outcome: "refused", refusal: refused } })
    : command(bin, record, op);
  const r = await f.controller.call({ action: "start", threadId: "thr_example" });
  assert.equal(r.ok, false); assert.equal(r.started, false); assert.equal(r.canStart, false); assert.deepEqual(r.refused, refused);
  assert.match(r.message, /^looptender refused to start this loop: loop other-loop is registered and enabled; current activity is unverified/);
  assert.match(r.message, /Nothing was started\./);
  assert.equal(f.calls.filter(c => c === "start").length, 1);
  // A start failure without a structured reason keeps the existing wording.
  f.d.command = async (bin, record, op) => op === "start" ? { code: 1, data: null } : command(bin, record, op);
  const plain = await f.controller.call({ action: "start", threadId: "thr_example" });
  assert.equal(plain.refused, undefined); assert.match(plain.message, /Start could not be confirmed/);
});

test("start gets --json only when the preview it was created from advertised it, with the same binary", async () => {
  for (const tc of [
    { name: "advertised", advertised: true, laterBin: "keepgoing", json: true },
    { name: "not advertised", advertised: false, laterBin: "keepgoing", json: false },
    { name: "advertised, then a different binary configured", advertised: true, laterBin: "/opt/other/keepgoing", json: false },
  ]) {
    const f = fixture();
    const init = f.d.init;
    f.d.init = async (...args) => {
      const r = await init(...args);
      return tc.advertised && "plan" in r ? { plan: { ...r.plan, startJson: true as const } } : r;
    };
    const seen: (true | undefined)[] = [];
    const command = f.d.command;
    f.d.command = async (bin, record, op, json) => { if (op === "start") seen.push(json); return command(bin, record, op, json); };
    const p = await f.preview(); const created = await f.create(p.ticket);
    assert.equal(created.ok, true, tc.name);
    assert.equal(f.records()[0].startJson, tc.advertised ? true : undefined, tc.name);
    f.d.binary = async () => tc.laterBin;
    // The fixture's target check does not depend on the binary.
    await f.controller.call({ action: "start", threadId: "thr_example" });
    assert.deepEqual(seen, [tc.json ? true : undefined], tc.name);
  }
});

test("with --json a start is confirmed only by its own report, not by its exit code alone", async () => {
  for (const tc of [
    { name: "report says started", data: { schemaVersion: 1, outcome: "started" }, started: true },
    { name: "exit 0 with no report", data: null, started: false },
    { name: "exit 0 with another outcome", data: { schemaVersion: 1, outcome: "refused" }, started: false },
  ]) {
    const f = fixture();
    const init = f.d.init;
    f.d.init = async (...args) => {
      const r = await init(...args);
      return "plan" in r ? { plan: { ...r.plan, startJson: true as const } } : r;
    };
    const command = f.d.command;
    f.d.command = async (bin, record, op, json) => op === "start" ? (f.calls.push("start"), { code: 0, data: tc.data }) : command(bin, record, op, json);
    const p = await f.preview(); await f.create(p.ticket);
    const r = await f.controller.call({ action: "start", threadId: "thr_example" });
    assert.equal(r.started === true, tc.started, tc.name); assert.equal(r.ok, tc.started, tc.name);
    if (!tc.started) assert.match(r.message, /could not be confirmed/, tc.name);
  }
});

test("a preview whose plan does not report the asked-for limits is refused before anything is created", async () => {
  const f = fixture();
  const bounds = { maxSends: 40, noProgressTimeout: "24h" as const };
  const p = await f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task" }, bounds);
  assert.equal(p.ok, false); assert.match(p.message, /did not report the loop-wide limits/); assert.equal(p.ticket, undefined);
  assert.equal(f.records().length, 0); assert.ok(!f.calls.includes("create"));
});

test("following the standard list is offered only when available, bound to the preview, and recorded", async () => {
  const f = fixture();
  assert.equal((await f.controller.call({ action: "inspect", threadId: "thr_example" })).standardRoutes, undefined);
  f.d.standardRoutes = async () => true;
  assert.equal((await f.controller.call({ action: "inspect", threadId: "thr_example" })).standardRoutes, true);
  f.d.standardRoutes = async () => { throw new Error("host unavailable"); };
  assert.equal((await f.controller.call({ action: "inspect", threadId: "thr_example" })).standardRoutes, undefined, "a failure to tell offers nothing");
  const routes = { list: "standard" as const, handoffOn: "rate_limit" as const, apply: [{ id: "codex-large", model: "example-large", group: "codex-large" }] };
  const seen: (boolean | undefined)[] = [];
  const init = f.d.init;
  f.d.init = async (bin, target, name, task, dry, goal, options) => {
    const follow = options?.followStandard;
    seen.push(follow);
    const r = await init(bin, target, name, task, dry, goal, options);
    return follow && "plan" in r ? { plan: { ...r.plan, routes } } : r;
  };
  const call = (action: "preview" | "create", followStandard?: boolean, ticket?: string) => f.controller.call({ action, threadId: "thr_example", name: "example-loop", task: "Fictional private task", ticket, ...(followStandard ? { followStandard } : {}) });
  const p = await call("preview", true);
  assert.equal(p.ok, true); assert.deepEqual(p.plan?.routes, routes); assert.match(p.message, /hands off to it on a rate limit/);
  // The choice cannot be dropped at creation.
  assert.equal((await call("create", false, p.ticket)).ok, false);
  const again = await call("preview", true);
  const created = await call("create", true, again.ticket);
  assert.equal(created.ok, true, created.message); assert.equal(f.records()[0].followsStandard, true);
  assert.ok(seen.every(x => x === true), JSON.stringify(seen));
  // A following loop reports its routes' redundancy; that is not a mismatch for it.
  // Its status says it follows the list, which is what decides.
  Object.assign(f.state, { redundancy: { healthy: [], eligible: [], distinct: 0, min: 1, span: "provider", meets: false }, routes: { source: "standard" }, target: "codex-large" });
  assert.equal((await f.controller.call({ action: "inspect", threadId: "thr_example" })).ok, true);
});

test("a preview that does not come back with the route choice asked for is refused", async () => {
  const f = fixture();
  const asked = await f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task", followStandard: true });
  assert.equal(asked.ok, false); assert.equal(asked.ticket, undefined);
  // A single-agent setup whose status reports other routes is still refused.
  const p = await f.preview(); await f.create(p.ticket);
  (f.state as Record<string, unknown>).redundancy = { healthy: [], min: 1 };
  assert.equal((await f.controller.call({ action: "inspect", threadId: "thr_example" })).canStart, false);
});

test("an imported registry reference never inherits setup Start even with otherwise healthy diagnostics",async()=>{
  const f=fixture();
  await f.d.save([{...f.target,id:"imported-example",loop:f.plan.loop,configPath:f.plan.configPath,registryId:"loop_0123456789abcdef0123456789abcdef",registryStateDir:f.plan.stateDir}]);
  const result=await f.controller.call({action:"start",threadId:f.target.threadId});
  assert.equal(result.canStart,false);assert.ok(!f.calls.includes("start"));
});

test("publication failures preserve created identity and never replay lifecycle to repair visibility", async () => {
  const f = fixture();
  const init = f.d.init;
  f.d.init = async (...args) => {
    const r = await init(...args);
    return "plan" in r && !args[4] ? { ...r, registration: { state: "repair_needed", source: "cli_registry" } } : r;
  };
  const created = await f.create((await f.preview()).ticket);
  assert.equal(created.ok, true); assert.equal(created.record?.publication?.state, "repair_needed");
  assert.match(created.message, /do not repeat setup, start or move/);
  const id = created.record?.id;
  const original = f.d.command;
  f.d.command = async (...args) => {
    const r = await original(...args);
    return args[2] === "start" ? { ...r, registration: { state: "registered", source: "cli_registry", id: "loop_" + "a".repeat(32) } } : r;
  };
  const started = await f.controller.call({ action: "start", threadId: f.target.threadId });
  assert.equal(started.started, true); assert.equal(started.record?.id, id);
  assert.equal(f.records()[0]?.publication?.state, "registered");
  assert.equal(f.calls.filter(x => x === "create").length, 1);
  assert.equal(f.calls.filter(x => x === "start").length, 1);
});

test("Keep this conversation going sends the fixed task plus an optional one-line note, shown in the preview", async () => {
  const { KEEP_GOING_TASK } = await import("./setup-contract.ts");
  const f = fixture();
  const sent: string[] = [];
  f.d.init = async (_bin, _target, _name, task, dry) => { sent.push(task); f.calls.push(dry ? "preview" : "create"); return { plan: structuredClone(f.plan) }; };
  const preview = (note?: string) => f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", mode: "conversation", ...(note === undefined ? {} : { note }) });
  const p = await preview();
  assert.equal(p.ok, true); assert.equal(p.task, KEEP_GOING_TASK); assert.equal(sent[0], KEEP_GOING_TASK);
  // The task says what to do, and what to do when there is nothing to continue.
  assert.match(KEEP_GOING_TASK, /most recent instructions/); assert.match(KEEP_GOING_TASK, /limits or approvals/);
  assert.match(KEEP_GOING_TASK, /mark the loop complete/); assert.match(KEEP_GOING_TASK, /await-user when what remains needs the person/);
  assert.match(KEEP_GOING_TASK, /no task to continue/);
  // Create must carry the same mode and note; a different note invalidates the preview.
  const created = await f.controller.call({ action: "create", threadId: "thr_example", ticket: p.ticket, mode: "conversation" });
  assert.equal(created.ok, true); assert.equal(sent.at(-1), KEEP_GOING_TASK);
  const g = fixture();
  g.d.init = f.d.init;
  const noted = await g.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", mode: "conversation", note: "  Skip the docs for now  " });
  assert.equal(noted.task, `${KEEP_GOING_TASK}\n\nNote from the person: Skip the docs for now`);
  const changed = await g.controller.call({ action: "create", threadId: "thr_example", ticket: noted.ticket, mode: "conversation", note: "Something else" });
  assert.equal(changed.ok, false); assert.match(changed.message, /preview expired or its task/);
  assert.equal(g.records().length, 0);
  // One line only; the typed task is not used in this mode.
  const multi = await g.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", mode: "conversation", note: "a\nb" });
  assert.equal(multi.ok, false);
  const h = fixture(); h.d.init = f.d.init;
  const own = await h.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", mode: "conversation", task: "ignored" });
  assert.equal(own.task, KEEP_GOING_TASK);
});

test("the typed task is unchanged, and an empty one is still refused", async () => {
  const f = fixture();
  const p = await f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", mode: "own", task: "Fictional private task" });
  assert.equal(p.ok, true); assert.equal(p.task, undefined);
  const none = await f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", mode: "own", task: "  " });
  assert.equal(none.ok, false);
});

test("inspect reports what thread metadata says about having a turn, and unknown when it cannot tell", async () => {
  const f = fixture();
  f.d.conversation = async () => "none";
  assert.equal((await f.controller.call({ action: "inspect", threadId: "thr_example" })).conversation, "none");
  f.d.conversation = async () => { throw new Error("PRIVATE"); };
  const failed = await f.controller.call({ action: "inspect", threadId: "thr_example" });
  assert.equal(failed.conversation, "unknown"); assert.ok(!JSON.stringify(failed).includes("PRIVATE"));
  delete f.d.conversation;
  assert.equal((await f.controller.call({ action: "inspect", threadId: "thr_example" })).conversation, "unknown");
});

test("a pending thread is reported as having no turn together with an offered standard route list", async () => {
  const f = fixture();
  f.d.conversation = async () => "none";
  f.d.standardRoutes = async () => true;
  const r = await f.controller.call({ action: "inspect", threadId: "thr_example" });
  assert.equal(r.conversation, "none"); assert.equal(r.standardRoutes, true);
  f.d.standardRoutes = async () => { throw new Error("PRIVATE"); };
  const r2 = await f.controller.call({ action: "inspect", threadId: "thr_example" });
  assert.equal(r2.conversation, "none"); assert.equal(r2.standardRoutes, undefined);
});

test("the note is one trimmed line of at most 300 characters", async () => {
  const f = fixture();
  f.d.init = async () => ({ plan: structuredClone(f.plan) });
  const preview = (note: string) => f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", mode: "conversation", note });
  for (const bad of ["a b", "a\u0085b", "a b", "x".repeat(301)]) assert.equal((await preview(bad)).ok, false, JSON.stringify(bad));
  assert.equal((await preview("x".repeat(300) + "   ")).ok, true);
});

test("an enabled loop nothing supervises can still be started: that error is what Start fixes", async () => {
  const f = fixture(); await f.create((await f.preview()).ticket); f.calls.length = 0;
  f.state.controlState = "enabled";
  f.doctor.checks.push({ id: "supervisor.schedule", status: "error", message: "Unsupervised: it is on and not held, but nothing has checked it" });
  f.exit.doctor = 1;
  const started = await f.controller.call({ action: "start", threadId: "thr_example" });
  assert.equal(started.ok, true); assert.equal(started.started, true); assert.equal(f.calls.filter(x => x === "start").length, 1);
  // Any other error still blocks it.
  const g = fixture(); await g.create((await g.preview()).ticket); g.calls.length = 0;
  g.state.controlState = "enabled";
  g.doctor.checks.push({ id: "supervisor.schedule", status: "error", message: "Unsupervised" }, { id: "config", status: "error", message: "Fixture failure" });
  g.exit.doctor = 1;
  const r = await g.controller.call({ action: "start", threadId: "thr_example" });
  assert.notEqual(r.canStart, true); assert.ok(!g.calls.includes("start"));
});

test("a takeover the CLI offers is off by default, can be opted into, and binds the creation", async () => {
  for (const takeover of ["off", "on"] as const) {
    const f = fixture();
    const seen: unknown[] = [];
    const offer = { provider: "claude-code", model: "example-claude-model" };
    f.d.init = async (_bin, _target, _name, _task, dry, _goal, options) => {
      const choice = options?.takeover;
      seen.push(choice ?? "none asked"); f.calls.push(dry ? "preview" : "create");
      if (choice === "detect") return { plan: { ...structuredClone(f.plan), takeoverOffer: offer } };
      if (choice === "none" || choice === undefined) return { plan: structuredClone(f.plan) };
      return { plan: { ...structuredClone(f.plan), takeover: { provider: choice.provider, model: choice.model, permission: "accept-edits", text: "On a usage limit on codex: a new conversation on claude-code takes over." } } };
    };
    const p = await f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task", ...(takeover === "on" ? { takeover } : {}) });
    assert.equal(p.ok, true, p.message);
    if (takeover === "on") {
      assert.deepEqual(seen, ["detect", offer]);
      assert.deepEqual(p.plan?.takeoverOffer, offer, "the offer stays available in Options to turn on");
      assert.equal(p.plan?.takeover?.provider, "claude-code");
      assert.match(p.message, /a new conversation on claude-code takes over/);
    } else {
      assert.deepEqual(seen, ["none"], "takeover off skips --detect-takeover and passes none directly");
      assert.equal(p.plan?.takeover, undefined);
      assert.equal(p.plan?.takeoverOffer, undefined);
    }
    // Created with the previewed choice, never re-detected; a changed choice is refused.
    assert.equal((await f.controller.call({ action: "create", threadId: "thr_example", ticket: p.ticket, task: "Fictional private task", takeover: takeover === "on" ? "off" : "on" })).ok, false);
    const again = await f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task", takeover });
    if (takeover === "on") {
      assert.deepEqual(seen.slice(-1), [offer], "subsequent preview reuses cached offer without re-detecting");
    } else {
      assert.deepEqual(seen.slice(-1), ["none"]);
    }
    const created = await f.controller.call({ action: "create", threadId: "thr_example", ticket: again.ticket, task: "Fictional private task", takeover });
    assert.equal(created.ok, true, created.message);
    assert.deepEqual(seen.slice(-2), takeover === "on" ? [offer, offer] : ["none", "none"]);
  }
});

test("inspect and preview surface threadMeta from BB metadata and fall back safely when unavailable", async () => {
  const f = fixture();
  f.target.provider = "acp-antigravity";
  f.plan.provider = "acp-antigravity";
  f.d.threadMeta = async () => ({ provider: "acp-antigravity", providerLabel: "Antigravity", model: "gemini-4-neon", modelLabel: "Gemini 4 Neon", reasoningLevel: "high" });
  const inspected = await f.controller.call({ action: "inspect", threadId: "thr_example" });
  assert.deepEqual(inspected.threadMeta, { provider: "acp-antigravity", providerLabel: "Antigravity", model: "gemini-4-neon", modelLabel: "Gemini 4 Neon", reasoningLevel: "high" });
  const preview = await f.preview();
  assert.deepEqual(preview.threadMeta, inspected.threadMeta);

  // A threadMeta lookup error falls back to target.provider without leaking error text.
  f.d.threadMeta = async () => { throw new Error("PRIVATE-META-ERROR"); };
  const fallback = await f.controller.call({ action: "inspect", threadId: "thr_example" });
  assert.deepEqual(fallback.threadMeta, { provider: "acp-antigravity" });
  assert.ok(!JSON.stringify(fallback).includes("PRIVATE-META-ERROR"));
});

test("a CLI that offers no takeover is asked nothing more", async () => {
  const f = fixture();
  const seen: unknown[] = [];
  const init = f.d.init;
  f.d.init = async (...args) => { seen.push(args[6]?.takeover ?? "none asked"); return init(...args); };
  for (const takeover of ["on", "off"] as const) {
    const p = await f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task", takeover });
    assert.equal(p.ok, true); assert.equal(p.plan?.takeover, undefined); assert.equal(p.plan?.takeoverOffer, undefined);
  }
  assert.deepEqual(seen, ["detect", "none"], "on asks what is usable; off passes none directly");
});

test("a takeover: on preview that finds no offer binds the ticket to takeover: off so Create succeeds", async () => {
  const f = fixture();
  const p = await f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task", takeover: "on" });
  assert.equal(p.ok, true);
  assert.equal(p.plan?.takeover, undefined);
  const created = await f.controller.call({ action: "create", threadId: "thr_example", ticket: p.ticket, task: "Fictional private task", takeover: "off" });
  assert.equal(created.ok, true, created.message);
});

test("continuationCandidates and threadTitle are surfaced on inspect; succeeds is validated and bound to preview", async () => {
  const f = fixture();
  const candidates = [
    { configPath: "/private/example-prev/looptender.yaml", loop: "example-prev", displayName: "Example Work", project: "example", sameProject: true, controlState: "paused", archived: false },
  ];
  const candidateQueries: Array<string | undefined> = [];
  f.d.threadTitle = async () => "Fix token refresh (Claude 4)";
  f.d.continuationCandidates = async (_bin, _target, configPath) => {
    candidateQueries.push(configPath);
    return candidates;
  };
  const form = { form: "continue" as const };
  let seenSucceeds: string | undefined;
  const baseInit = f.d.init;
  f.d.init = async (bin, target, name, task, dry, goal, options) => {
    seenSucceeds = options?.succeeds;
    const res = await baseInit(bin, target, name, task, dry, goal, options);
    if ("plan" in res && !dry) return { ...res, warnings: ["init: warning: example non-fatal notice"] };
    return res;
  };
  const inspected = await f.controller.call({ action: "inspect", threadId: "thr_example" });
  assert.equal(inspected.threadTitle, "Fix token refresh (Claude 4)");
  assert.deepEqual(inspected.continuationCandidates, candidates);

  // Arbitrary browser-supplied configPath not in continuationCandidates is refused.
  const bad = await f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task", succeeds: "/private/unknown/looptender.yaml", appForm: form });
  assert.equal(bad.ok, false);
  assert.match(bad.message, /not registered or configured/);

  const p = await f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task", succeeds: candidates[0]!.configPath, appForm: form });
  assert.equal(p.ok, true, p.message);
  assert.equal(seenSucceeds, candidates[0]!.configPath);
  assert.deepEqual(p.plan?.succeeds, { configPath: candidates[0]!.configPath, loop: "example-prev", displayName: "Example Work", held: true });
  assert.deepEqual(candidateQueries, [undefined, "/private/unknown/looptender.yaml", candidates[0]!.configPath], "inspect lists all; preview queries only the selected succeeds path");

  // Changing or dropping succeeds invalidates the preview ticket.
  const mismatched = await f.controller.call({ action: "create", threadId: "thr_example", ticket: p.ticket, task: "Fictional private task" });
  assert.equal(mismatched.ok, false);

  const p2 = await f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task", succeeds: candidates[0]!.configPath, appForm: form });
  const created = await f.controller.call({ action: "create", threadId: "thr_example", ticket: p2.ticket, task: "Fictional private task", succeeds: candidates[0]!.configPath, appForm: { ...form, ticket: p2.ticket! } });
  assert.equal(created.ok, true, created.message);
  assert.deepEqual(created.warnings, ["init: warning: example non-fatal notice"]);
});

test("start reports service persistence when command returns method service", async () => {
  const f = fixture();
  const baseCmd = f.d.command;
  f.d.command = async (bin, record, op, json) => {
    const res = await baseCmd(bin, record, op, json);
    return op === "start" ? { ...res, method: "service" as const } : res;
  };
  const created = await f.create((await f.preview()).ticket);
  assert.equal(created.ok, true);
  const started = await f.controller.call({ action: "start", threadId: "thr_example" });
  assert.equal(started.ok, true);
  assert.equal(started.started, true);
  assert.match(started.message, /user service installed; survives reboot/);
});

test("task UTF-8 boundary is shared by preview and create without changing any bytes", async () => {
  for (const task of ["a".repeat(1048576), "界".repeat(349525) + "x", "🙂".repeat(262144), "\n" + "\u0001".repeat(1048573) + "x\n"]) {
    const f = fixture(); const inputs: string[] = [];
    f.d.init = async (_bin, _target, _name, text) => { inputs.push(text); return { plan: structuredClone(f.plan) }; };
    const input = { action: "preview" as const, threadId: f.target.threadId, name: "example-loop", task };
    const p = await f.controller.call(input);
    assert.equal(p.ok, true, p.message);
    const c = await f.controller.call({ ...input, action: "create", ticket: p.ticket });
    assert.equal(c.ok, true, c.message); assert.equal(inputs.length, 3); assert.ok(inputs.every(text => text === task));
    assert.ok(!f.calls.includes("start"));
  }
});

test("oversized or malformed task rejection retains input and creates no setup", async () => {
  for (const task of ["a".repeat(1048577), "界".repeat(349526), "🙂".repeat(262144) + "x", "bad\ud800text", "bad\udc00text"]) {
    const f = fixture(); let initCalls = 0;
    f.d.init = async () => { initCalls++; return { plan: f.plan }; };
    const input = { action: "preview" as const, threadId: f.target.threadId, name: "example-loop", task };
    const r = await f.controller.call(input);
    assert.equal(r.ok, false); assert.match(r.message, /1048576|Unicode/);
    assert.equal(input.task, task); assert.equal(initCalls, 0); assert.equal(f.records().length, 0);
    assert.ok(!r.message.includes("bad"));
  }
});

test("preview digest binds task whitespace and unchanged creation receives every byte", async () => {
  for (const change of ["", " ", "\n"]) {
    const f = fixture();
    const task = " \t\nFictional 界🙂 task\n  Acceptance: verify the example.\n\t ";
    const seen: string[] = [];
    f.d.init = async (_bin, _target, _name, value, dry) => {
      seen.push(value); f.calls.push(dry ? "preview" : "create");
      return { plan: structuredClone(f.plan) };
    };
    const request = { threadId: f.target.threadId, name: "example-loop", task };
    const preview = await f.controller.call({ ...request, action: "preview" });
    assert.equal(preview.ok, true); assert.ok(preview.ticket);
    const created = await f.controller.call({ ...request, action: "create", ticket: preview.ticket, task: task + change });
    assert.equal(created.ok, change === "");
    assert.deepEqual(seen, change === "" ? [task, task, task] : [task]);
    assert.ok(!f.calls.includes("start"));
  }
});

test("a Continue preview or create refused because the earlier loop is held for a refused turn creates nothing and offers no override", async () => {
  const candidates = [
    { configPath: "/private/example-prev/looptender.yaml", loop: "example-prev", project: "example", sameProject: true, controlState: "awaiting user", archived: false },
  ];
  const held = { code: "predecessor_held" as const, otherLoop: "example-prev", successionHold: "refused" as const };
  for (const at of ["preview", "create"] as const) {
    const f = fixture();
    f.d.continuationCandidates = async () => candidates;
    const init = f.d.init;
    f.d.init = async (bin, target, name, task, dry, goal, options) => {
      assert.equal(options?.succeeds, candidates[0]!.configPath);
      if ((at === "preview" && dry) || (at === "create" && !dry)) { f.calls.push(dry ? "preview" : "create"); return { refused: held }; }
      return init(bin, target, name, task, dry, goal, options);
    };
    const request = { threadId: "thr_example", name: "example-loop", task: "Fictional private task", succeeds: candidates[0]!.configPath };
    // As the app's form sends it (app-form.ts).
    const p = await f.controller.call({ action: "preview", ...request, appForm: { form: "continue" } });
    const r = at === "preview" ? p : await f.controller.call({ action: "create", ...request, ticket: p.ticket, appForm: { form: "continue", ticket: p.ticket! } });
    assert.equal(r.ok, false, at); assert.deepEqual(r.refused, held);
    assert.equal(r.plan, undefined, `${at}: no preview is shown`);
    assert.match(r.message, /it would continue the work of loop example-prev, and it is held with a question after a long streak of turns the model or provider declined/);
    assert.match(r.message, /Nothing was created/);
    assert.equal(f.records().length, 0, `${at}: no reference is saved`);
    assert.ok(!f.calls.includes("start"), `${at}: nothing is started`);
  }
});

test("a decisions record choice binds the preview, is passed through every init call, and is off unless asked", async () => {
  const f = fixture(); const seen: unknown[] = [];
  const path = "/private/example/decisions/release-prep.md";
  f.d.init = async (_bin, _target, _name, _task, dry, _withGoal, options) => {
    const decisionsRecord = options?.decisionsRecord;
    seen.push(decisionsRecord); f.calls.push(dry ? "preview" : "create");
    return { plan: { ...f.plan, ...(typeof decisionsRecord === "object" ? { decisionsRecord: { path: decisionsRecord.path, source: decisionsRecord.create ? "created" as const : "named" as const } } : {}) } };
  };
  const request = { threadId: f.target.threadId, name: "example-loop", task: "Fictional private task" };
  const plain = await f.controller.call({ ...request, action: "preview" });
  assert.equal(plain.plan?.decisionsRecord, undefined); assert.deepEqual(seen, [undefined]);
  const choice = { path, create: true };
  const p = await f.controller.call({ ...request, action: "preview", decisionsRecord: choice });
  assert.equal(p.plan?.decisionsRecord?.path, path);
  // Dropping or changing it at creation invalidates the preview.
  for (const changed of [undefined, { path, create: false }, "decline" as const]) {
    const again = await f.controller.call({ ...request, action: "preview", decisionsRecord: choice });
    const r = await f.controller.call({ ...request, action: "create", ticket: again.ticket, ...(changed ? { decisionsRecord: changed } : {}) });
    assert.equal(r.ok, false); assert.ok(!f.calls.includes("create"));
  }
  void p;
  const again = await f.controller.call({ ...request, action: "preview", decisionsRecord: choice });
  const created = await f.controller.call({ ...request, action: "create", ticket: again.ticket, decisionsRecord: { ...choice } });
  assert.equal(created.ok, true);
  assert.ok(seen.slice(1).every(s => JSON.stringify(s) === JSON.stringify(choice)) && seen.length >= 7);
  assert.ok(!f.calls.includes("start"));
});

test("the decisions record path must be absolute and printable before it is ever sent", async () => {
  const { decisionsRecordPathSchema } = await import("./setup-contract.ts");
  for (const ok of ["/private/example/decisions.md", "C:\\private\\decisions.md", "/private/example/décisions notes.md"]) assert.ok(decisionsRecordPathSchema.safeParse(ok).success, ok);
  for (const bad of ["decisions.md", "/private/a\nb.md", "/private/a\u001b[2Jb.md", "/private/a\u202eb.md", "/" + "a".repeat(1100)]) assert.ok(!decisionsRecordPathSchema.safeParse(bad).success, JSON.stringify(bad));
});

// Every code the succession guard can give, and one from a newer looptender,
// reaches the Continue form as a refusal with the guard's reason, through
// the host's parsing of init's JSON: nothing is created, no preview is shown,
// and no override is offered.
test("each succession hold code, and an unknown future one, comes back from the host as the guard's reason, never as a failed setup", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-plugin-holds-")));
  try {
    const candidates = [{ configPath: "/private/example-prev/looptender.yaml", loop: "example-prev", project: "example", sameProject: true, controlState: "awaiting user", archived: false }];
    const words: Record<string, RegExp> = {
      pending_transfer: /a transfer of it is pending/, stopped: /a stop is requested on it/, paused: /it is paused, which only a person's resume clears/,
      completed: /it is marked complete/, waiting: /waiting for a condition the supervisor checks/, awaiting_person: /it is waiting for a person: an await-user its own thread did not set/,
      hold_origin_unknown: /its history cannot confirm that its own thread set that hold/,
      example_future_hold: /held for a reason this version of the plugin does not describe \(example_future_hold\)/,
    };
    for (const hold of [...guardHoldCodes, "example_future_hold"]) {
      const f = fixture();
      f.d.continuationCandidates = async () => candidates;
      f.d.init = async (bin, target, name, task, dry, _goal, options) => {
        const succeeds = options?.succeeds;
        f.calls.push(dry ? "preview" : "create");
        // What the host returns for init's structured refusal on stdout.
        return setupOnHost({ bin, target: { ...target, project: root }, name, task, dryRun: dry, ...(succeeds ? { succeeds } : {}) }, undefined,
          async () => ({ code: 1, data: { schemaVersion: 1, outcome: "refused", refusal: { code: "predecessor_held", otherLoop: "example-prev", successionHold: hold } } }));
      };
      // As the app's form sends it (app-form.ts).
      const r = await f.controller.call({ action: "preview", threadId: "thr_example", name: "example-loop", task: "Fictional private task", succeeds: candidates[0]!.configPath, appForm: { form: "continue" } });
      assert.equal(r.ok, false, hold);
      assert.deepEqual(r.refused, { code: "predecessor_held", otherLoop: "example-prev", successionHold: hold }, hold);
      assert.equal(r.plan, undefined, hold);
      assert.match(r.message, /^looptender refused to set up this loop: it would continue the work of loop example-prev, and /, hold);
      if (words[hold]) assert.match(r.message, words[hold]!, hold);
      assert.match(r.message, /Nothing was created\./, hold);
      assert.match(r.message, /it is not offered here\.$/, hold);
      assert.ok(!/failed|exit 1/i.test(r.message), `${hold}: reads as a failure`);
      if (["paused", "stopped", "completed", "waiting", "awaiting_person", "hold_origin_unknown"].includes(hold)) {
        assert.match(r.message, /holds its own loop with await-user from its own thread, not with pause/, hold);
      }
      assert.equal(f.records().length, 0, hold);
      assert.ok(!f.calls.includes("start"), hold);
    }
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("displayName is cleaned, bound to the preview ticket, and forwarded to init on preview and create", async () => {
  const f = fixture();
  const seen: Array<string | undefined> = [];
  f.d.init = async (_bin, _target, _name, _task, dry, _withGoal, options) => {
    seen.push(options?.displayName);
    f.calls.push(dry ? "preview" : "create");
    return { plan: { ...f.plan, ...(options?.displayName ? { displayName: options.displayName } : {}) } };
  };
  const request = { threadId: f.target.threadId, name: "example-loop", displayName: "Example · COORDINATOR (Antigravity)", task: "Fictional private task" };
  // Whitespace/control-only displayName is refused before calling init.
  const bad = await f.controller.call({ ...request, displayName: "  \t  ", action: "preview" });
  assert.equal(bad.ok, false);
  assert.match(bad.message, /readable loop name/);
  assert.equal(seen.length, 0);

  const p = await f.controller.call({ ...request, action: "preview" });
  assert.equal(p.ok, true, p.message);
  assert.equal(p.plan?.displayName, "Example · COORDINATOR (Antigravity)");

  // Changing displayName after preview invalidates the ticket.
  const stale = await f.controller.call({ ...request, displayName: "Other Name", action: "create", ticket: p.ticket });
  assert.equal(stale.ok, false);
  assert.equal(f.records().length, 0);

  // Changing slug name after preview invalidates the ticket.
  const pSlug = await f.controller.call({ ...request, action: "preview" });
  assert.equal(pSlug.ok, true);
  const staleName = await f.controller.call({ ...request, name: "other-loop", action: "create", ticket: pSlug.ticket });
  assert.equal(staleName.ok, false);
  assert.match(staleName.message, /\bname\b/);
  assert.equal(f.records().length, 0);

  // Matching displayName succeeds across re-check and create.
  const p2 = await f.controller.call({ ...request, action: "preview" });
  assert.equal(p2.ok, true);
  const c = await f.controller.call({ ...request, action: "create", ticket: p2.ticket });
  assert.equal(c.ok, true, c.message);
  assert.deepEqual(seen, [
    "Example · COORDINATOR (Antigravity)",
    "Example · COORDINATOR (Antigravity)",
    "Example · COORDINATOR (Antigravity)",
    "Example · COORDINATOR (Antigravity)",
    "Example · COORDINATOR (Antigravity)",
  ]);
});
