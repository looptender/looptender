import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdir, mkdtemp, realpath, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createFakePluginHost, makeHostResponse, makePluginAgentConfigurationContext, makeMessageDispatchHookContext, makeThreadResponse } from "@get-bb/plugin-sdk/testing";
import plugin from "./server.ts";
import { hostContract } from "./host-contract.ts";
import { setupResult } from "./setup-contract.ts";
import { setupOnHost, type Execute } from "./setup-host.ts";
import { newThreadResult, marker, DEFAULT_BOUNDS } from "./new-thread-contract.ts";
import { writeStandIn } from "./stand-in.ts";

const TASK = "Fictional private task. Done when the example passes.";

async function world(options: { mode?: "manual" | "automatic"; storedMode?: unknown; program?: "present" | "missing"; hook?: "absent" | "refused"; setups?: number; cli?: string; agentAdd?: boolean; registered?: { recognized: { registryId: string; loop: string; controlState?: string; attachable: boolean; reason?: "several" | "fallbacks" | "owner" | "transfer" | "location" | "provider" | "unverified" }[]; complete: boolean; undetermined?: number } } = {}) {
  const dir = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-new-thread-")));
  const program = join(dir, "keepgoing-stand-in");
  await writeStandIn(program, "#!/bin/sh\n[ \"$1\" = version ] && exit 0\nexit 9\n");
  const created = Date.now() + 60_000;
  const thread = makeThreadResponse({ id: "thr_new", environmentId: "env_example", projectId: "proj_example", providerId: "example-provider", title: "Fictional private task", status: "pending", createdAt: created });
  const host = makeHostResponse({ id: "host_example", status: "connected" });
  const project = join(dir, "example-app");
  if (options.cli) await mkdir(project);
  const environment = { id: "env_example", projectId: "proj_example", hostId: host.id, path: options.cli ? project : "/projects/example-app", isGitRepo: true, status: "provisioning", hostLifecycle: "active", lifecycle: { phase: "active" } };
  const agent = { adapter: "bb", provider: "example-provider", bbThread: thread.id };
  const state = { loop: "release-notes-for-2-4", target: "primary", controlState: "disabled", control: {}, window: "open", state: {}, primaryAgent: agent, targetAgent: agent, daemon: { state: "not_recorded" } };
  const hostCalls: { method: string; input: unknown }[] = [];
  const flags = { failStart: false, dropLimits: false };
  const { bb, harness } = createFakePluginHost({
    pluginId: "keepgoing", agentSkillIds: ["keepgoing"], settings: { keepgoingPath: options.program === "missing" ? join(dir, "absent") : program, configs: "", ...(options.mode ? { newThreadStart: options.mode } : {}), ...(options.agentAdd ? { agentAdd: true } : {}) },
    sdk: { threads: { get: async () => thread, update: async () => thread }, environments: { get: async () => environment }, hosts: { get: async () => host }, threadSections: { list: async () => [], create: async ({ name }: { name: string }) => ({ id: "sec_looptender_example", name, createdAt: 1, updatedAt: 1 }) } },
    experimental_callHostRpc: async ({ method, input, hostId }) => {
      assert.equal(hostId, host.id);
      if (method === "attachment") return { recognition: options.registered ?? { recognized: [], complete: true } };
      hostCalls.push({ method, input });
      if (method === "init" && options.cli) {
        const cli: Execute = async (_bin, args) => {
          const flag = (name: string) => args[args.indexOf(name) + 1];
          const at = join(dir, "setup", flag("--name"));
          return { code: 0, data: { schemaVersion: 1, outcome: args.includes("--dry-run") ? "preview" : "created", loop: flag("--name"), project: flag("--project"), configPath: join(at, options.cli!), stateDir: join(at, "state"), taskPath: join(at, "task.md"),
            goal: { promptContext: true, titleSource: "loop_name", specificationSource: "task_snapshot", ...(args.includes("--dry-run") ? {} : { record: { id: "goal_0123456789abcdef0123456789abcdef", revision: 1, state: "recorded" } }) },
            primary: { agent: { adapter: "bb", bbThread: flag("--thread"), provider: flag("--provider") } }, fallbacks: [],
            limits: { interval: "5m0s", wakeEvery: "1h0m0s", stallAfter: "30m0s", backoff: "10m0s", maxNudges: 3, maxReprompts: 3, failoverOn: [], maxSends: Number(flag("--max-sends")), noProgressTimeout: flag("--no-progress-timeout") } } };
        };
        return setupOnHost(hostContract.init.input.parse(input), undefined, cli);
      }
      if (method === "init") {
        const p = hostContract.init.input.parse(input);
        return { plan: { withGoal: true, loop: p.name, project: p.target.project, configPath: "/private/release-notes/keepgoing.yaml", stateDir: "/private/release-notes/state", threadId: p.target.threadId, provider: p.target.provider,
          limits: { interval: "5m0s", wakeEvery: "1h0m0s", stallAfter: "30m0s", backoff: "10m0s", maxNudges: 3, maxReprompts: 3, ...(flags.dropLimits || !p.bounds ? {} : { maxSends: p.bounds.maxSends, noProgressTimeout: `${parseInt(p.bounds.noProgressTimeout)}h0m0s` }) } } };
      }
      const p = hostContract.command.input.parse(input);
      if (p.operation === "start" && flags.failStart) return { code: 1, data: null };
      if (p.operation === "start") { state.controlState = "enabled"; state.daemon = { state: "responsive" }; }
      return { code: 0, data: p.operation === "doctor" ? { schemaVersion: 1, targetAgent: agent, checks: [{ id: "agent.primary.target", status: "ok", message: "Fixture verified" }] } : p.operation === "status" ? state : null };
    },
  });
  if (options.setups) await bb.storage.kv.set("setups.v1", Array.from({ length: options.setups }, (_, i) => ({ id: `record-${i}`, loop: `example-${i}`, configPath: `/private/example-${i}/keepgoing.yaml`, threadId: `thr_other_${i}`, environmentId: "env_other", projectId: "proj_other", hostId: "host_other", project: "/projects/other", provider: "example-provider" })));
  const settings = { define: (descriptors: Parameters<typeof bb.settings.define>[0]) => {
    const handle = bb.settings.define(descriptors);
    return new Proxy(handle, { get: (target, key, receiver) => key === "get" ? async () => ({ ...(await target.get()), newThreadStart: options.storedMode }) : Reflect.get(target, key, receiver) });
  } };
  const api = options.hook || "storedMode" in options
    ? new Proxy(bb, { get: (target, key, receiver) => {
      if (key === "experimental_hooks" && options.hook) return options.hook === "absent" ? undefined : { on() { throw new Error("hook removed"); } };
      if (key === "settings" && "storedMode" in options) return settings;
      return Reflect.get(target, key, receiver);
    } })
    : bb;
  await plugin(api);
  const rpcOnce = async (input: unknown) => newThreadResult.parse(await harness.behavior.callRpc("newThread", input));
  const rpc = async (input: unknown) => {
    const first = await rpcOnce(input);
    if ((input as { action?: string }).action !== "outcome") return first;
    await settle();
    return rpcOnce(input);
  };
  const hook = (over: Parameters<typeof makeMessageDispatchHookContext>[0] = {}) => {
    const handler = harness.inspection.registrations.hooks["message.dispatch"]; assert.ok(handler, "the dispatch hook is registered");
    return handler(makeMessageDispatchHookContext({ thread, input: { text: TASK }, attempt: "start-turn", initiator: "user", senderThreadId: null, ...over }));
  };
  const settle = async () => {
    for (let quiet = 0, seen = -1, i = 0; quiet < 4 && i < 200; i++) {
      await new Promise(resolve => setTimeout(resolve, 15));
      quiet = hostCalls.length === seen ? quiet + 1 : 0; seen = hostCalls.length;
    }
  };
  const turnStarts = async () => { thread.status = "active"; await harness.behavior.emitThreadEvent("thread.active", { thread }); await settle(); };
  const done = async () => { await harness.lifecycle.dispose(); await rm(dir, { recursive: true, force: true }); };
  return { bb, harness, thread, environment, hostCalls, rpc, hook, settle, done, state, turnStarts, set failStart(v: boolean) { flags.failStart = v; }, set dropLimits(v: boolean) { flags.dropLimits = v; } };
}

test("review-first mode: a marked first message creates one bounded, switched-off setup for its thread once the environment is ready", async () => {
  const w = await world({ mode: "manual" });
  try {
    const armed = await w.rpc({ action: "arm", draftKey: "draft-example", projectId: "proj_example", bounds: DEFAULT_BOUNDS, shownMode: "manual" });
    assert.equal(armed.ok, true); assert.equal(armed.mode, "manual");
    const decision = await w.hook({ experimental_submission: { pluginId: "keepgoing", data: marker(armed.intent!) } });
    assert.deepEqual(decision, { action: "proceed" }, "the send is never delayed or refused");
    await w.settle();
    assert.equal(w.hostCalls.length, 0, "nothing runs before the first turn has started");
    assert.equal((await w.rpc({ action: "outcome", threadId: "thr_new" })).outcome?.state, "waiting");
    w.environment.status = "ready";
    assert.equal((await w.rpc({ action: "outcome", threadId: "thr_new" })).outcome?.state, "waiting");
    await w.settle(); assert.equal(w.hostCalls.length, 0);

    await w.turnStarts();
    const inits = w.hostCalls.filter(c => c.method === "init").map(c => hostContract.init.input.parse(c.input));
    assert.deepEqual(inits.map(i => i.dryRun), [true, true, false]);
    for (const i of inits) {
      assert.match(i.name, /^example-app-[a-z0-9]{4}$/); assert.ok(!/fictional|private|task/.test(i.name));
      assert.equal(i.task, TASK); assert.equal(i.withGoal, true); assert.deepEqual(i.bounds, DEFAULT_BOUNDS); assert.equal(i.target.threadId, "thr_new");
    }
    assert.equal(new Set(inits.map(i => i.name)).size, 1);
    const operations = w.hostCalls.filter(c => c.method === "command").map(c => hostContract.command.input.parse(c.input).operation);
    assert.ok(!operations.includes("start"), "manual mode starts nothing");

    const outcome = (await w.rpc({ action: "outcome", threadId: "thr_new" })).outcome!;
    assert.equal(outcome.state, "ready"); assert.equal(outcome.loop, inits[0].name); assert.deepEqual(outcome.bounds, DEFAULT_BOUNDS);
    for (const call of ["threads.spawn", "threads.send", "threads.fork", "threads.create", "threads.archive"]) assert.deepEqual(w.harness.inspection.sdk.callsTo(call), [], call);
    assert.deepEqual(w.harness.inspection.sdk.callsTo("threads.update"), [[{ threadId: "thr_new", sectionId: "sec_looptender_example" }]]);
    for (const key of ["setups.v1", "moves.v1"]) assert.ok(!/fictional/i.test(JSON.stringify(await w.bb.storage.kv.get(key) ?? null)), "no task text, and no title made from it, is stored");
    assert.equal(w.harness.inspection.logEntries.length, 0);
    assert.ok(!JSON.stringify([armed, outcome]).includes("Fictional"));
    await w.harness.behavior.callRpc("setup", { action: "start", threadId: "thr_new" });
    assert.equal(w.hostCalls.filter(c => c.method === "command" && hostContract.command.input.parse(c.input).operation === "start").length, 1);
  } finally { await w.done(); }
});

test("by default the bounded loop is started after creation, once; the mode is read on the server", async () => {
  const w = await world();
  try {
    w.environment.status = "ready";
    const armed = await w.rpc({ action: "arm", draftKey: "draft-example", projectId: "proj_example", bounds: { maxSends: 12, noProgressTimeout: "6h" }, shownMode: "automatic" });
    assert.equal(armed.mode, "automatic");
    await w.hook({ experimental_submission: { pluginId: "keepgoing", data: marker(armed.intent!) } });
    await w.turnStarts();
    const inits = w.hostCalls.filter(c => c.method === "init").map(c => hostContract.init.input.parse(c.input));
    assert.ok(inits.length > 0); for (const i of inits) assert.deepEqual(i.bounds, { maxSends: 12, noProgressTimeout: "6h" });
    const operations = w.hostCalls.filter(c => c.method === "command").map(c => hostContract.command.input.parse(c.input).operation);
    assert.equal(operations.filter(o => o === "start").length, 1);
    assert.equal((await w.rpc({ action: "outcome", threadId: "thr_new" })).outcome?.startedAutomatically, true);
    await w.harness.behavior.emitThreadEvent("thread.idle", { thread: w.thread, lastAssistantText: null });
    await w.rpc({ action: "outcome", threadId: "thr_new" }); await w.settle();
    assert.equal(w.hostCalls.filter(c => c.method === "command" && hostContract.command.input.parse(c.input).operation === "start").length, 1);
  } finally { await w.done(); }
});

test("an uncertain automatic start is not retried: the setup stays switched off with the reason", async () => {
  const w = await world();
  try {
    w.environment.status = "ready"; w.failStart = true;
    const armed = await w.rpc({ action: "arm", draftKey: "draft-example", projectId: "proj_example", bounds: DEFAULT_BOUNDS, shownMode: "automatic" });
    await w.hook({ experimental_submission: { pluginId: "keepgoing", data: marker(armed.intent!) } });
    await w.turnStarts();
    await w.harness.behavior.emitThreadEvent("thread.active", { thread: w.thread });
    await w.harness.behavior.emitThreadEvent("thread.idle", { thread: w.thread, lastAssistantText: null });
    const outcome = (await w.rpc({ action: "outcome", threadId: "thr_new" })).outcome!;
    await w.settle();
    assert.equal(outcome.state, "ready"); assert.equal(outcome.startedAutomatically, false);
    assert.match(outcome.message, /could not be confirmed, and it was not tried again/);
    assert.equal(w.hostCalls.filter(c => c.method === "command" && hostContract.command.input.parse(c.input).operation === "start").length, 1);
  } finally { await w.done(); }
});

test("messages without this plugin's marker pass through untouched: plain Enter, the CLI, another plugin, a forged marker", async () => {
  const w = await world();
  try {
    w.environment.status = "ready";
    const armed = await w.rpc({ action: "arm", draftKey: "draft-example", projectId: "proj_example", bounds: DEFAULT_BOUNDS, shownMode: "automatic" });
    const passes = [
      {},
      { experimental_submission: null },
      { experimental_submission: { pluginId: "another-plugin", data: marker(armed.intent!) } },
      { experimental_submission: { pluginId: "keepgoing", data: { v: 1, intent: "never-issued" } } },
      { experimental_submission: { pluginId: "keepgoing", data: "not a marker" } },
    ];
    for (const over of passes) assert.deepEqual(await w.hook(over), { action: "proceed" });
    await w.turnStarts();
    await w.harness.behavior.emitThreadEvent("thread.idle", { thread: w.thread, lastAssistantText: null });
    await w.settle();
    assert.equal(w.hostCalls.length, 0, "no setup for a thread that was not marked");
    assert.equal((await w.rpc({ action: "outcome", threadId: "thr_new" })).outcome?.state, "failed");
  } finally { await w.done(); }
});

test("a missing program keeps the control off with an explanation, and a deleted thread forgets the request", async () => {
  const missing = await world({ program: "missing" });
  try {
    for (const input of [{ action: "check" }, { action: "arm", draftKey: "d", projectId: "proj_example", bounds: DEFAULT_BOUNDS, shownMode: "manual" }]) {
      const r = await missing.rpc(input);
      assert.equal(r.ok, false); assert.match(r.message, /was not found or did not run/); assert.equal(r.intent, undefined);
    }
  } finally { await missing.done(); }
  const w = await world();
  try {
    const armed = await w.rpc({ action: "arm", draftKey: "draft-example", projectId: "proj_example", bounds: DEFAULT_BOUNDS, shownMode: "automatic" });
    await w.hook({ experimental_submission: { pluginId: "keepgoing", data: marker(armed.intent!) } });
    await w.harness.behavior.emitThreadEvent("thread.deleted", { thread: w.thread });
    w.environment.status = "ready";
    await w.turnStarts();
    assert.equal(w.hostCalls.length, 0);
    assert.equal((await w.rpc({ action: "outcome", threadId: "thr_new" })).outcome?.state, "none");
  } finally { await w.done(); }
});

test("a send BB rejected after the hook ran creates and starts nothing, even once the thread later runs a turn", async () => {
  const w = await world();
  try {
    w.environment.status = "ready";
    const armed = await w.rpc({ action: "arm", draftKey: "draft-example", projectId: "proj_example", bounds: DEFAULT_BOUNDS, shownMode: "automatic" });
    await w.hook({ experimental_submission: { pluginId: "keepgoing", data: marker(armed.intent!) } });
    assert.equal((await w.rpc({ action: "cancel", intent: armed.intent })).ok, true);
    await w.turnStarts();
    assert.equal(w.hostCalls.length, 0);
    const outcome = (await w.rpc({ action: "outcome", threadId: "thr_new" })).outcome!;
    assert.equal(outcome.state, "failed"); assert.match(outcome.message, /may not have been sent/);
  } finally { await w.done(); }
  const later = await world();
  try {
    later.environment.status = "ready";
    const armed = await later.rpc({ action: "arm", draftKey: "draft-example", projectId: "proj_example", bounds: DEFAULT_BOUNDS, shownMode: "automatic" });
    await later.hook({ experimental_submission: { pluginId: "keepgoing", data: marker(armed.intent!) } });
    await later.hook({ input: { text: "A different fictional message" } });
    await later.turnStarts();
    assert.equal(later.hostCalls.length, 0);
    assert.equal((await later.rpc({ action: "outcome", threadId: "thr_new" })).outcome?.state, "failed");
  } finally { await later.done(); }
});

test("an unreadable start setting is treated as review-first", async () => {
  for (const storedMode of ["whenever", 42, null, undefined]) {
  const w = await world({ storedMode });
  try {
    w.environment.status = "ready";
    const check = await w.rpc({ action: "check" });
    assert.equal(check.mode, "manual"); assert.deepEqual(check.setups, { used: 0, max: 32 });
    const armed = await w.rpc({ action: "arm", draftKey: "draft-example", projectId: "proj_example", bounds: DEFAULT_BOUNDS, shownMode: "automatic" });
    assert.equal(armed.mode, "manual");
    await w.hook({ experimental_submission: { pluginId: "keepgoing", data: marker(armed.intent!) } });
    await w.turnStarts();
    const operations = w.hostCalls.filter(c => c.method === "command").map(c => hostContract.command.input.parse(c.input).operation);
    assert.ok(w.hostCalls.some(c => c.method === "init")); assert.ok(!operations.includes("start"), String(storedMode));
  } finally { await w.done(); }
  }
});

test("the setup limit is checked before the send is armed, with the count", async () => {
  const w = await world({ setups: 32 });
  try {
    for (const input of [{ action: "check" }, { action: "arm", draftKey: "d", projectId: "proj_example", bounds: DEFAULT_BOUNDS, shownMode: "automatic" }]) {
      const r = await w.rpc(input);
      assert.equal(r.ok, false); assert.match(r.message, /already holds 32 of 32 setups/); assert.equal(r.intent, undefined);
    }
  } finally { await w.done(); }
});

test("without BB's dispatch hook only the New thread control is lost: status and controls on existing loops still load", async () => {
  for (const hook of ["absent", "refused"] as const) {
    const w = await world({ hook });
    try {
      for (const input of [{ action: "check" }, { action: "arm", draftKey: "d", projectId: "proj_example", bounds: DEFAULT_BOUNDS, shownMode: "automatic" }]) {
        const r = await w.rpc(input);
        assert.equal(r.ok, false, hook); assert.match(r.message, /does not offer the hook Add to Looptender needs/); assert.equal(r.intent, undefined);
      }
      const loops = await w.harness.behavior.callRpc("forThread", { threadId: "thr_new" }) as { loops: unknown[]; errors: unknown[] };
      assert.deepEqual(loops, { loops: [], errors: [] });
      const status = await w.harness.behavior.runCli(["status"]);
      assert.equal(status.exitCode, 0);
      const control = await w.harness.behavior.callRpc("control", { configPath: "/private/unlisted/keepgoing.yaml", action: "pause" }) as { ok: boolean; message: string };
      assert.equal(control.ok, false); assert.match(control.message, /not in the plugin's configured list/);
      assert.equal((await w.rpc({ action: "outcome", threadId: "thr_new" })).outcome?.state, "none");
    } finally { await w.done(); }
  }
});

test("the hook always answers proceed synchronously, whatever context it is handed", async () => {
  const w = await world();
  try {
    const handler = w.harness.inspection.registrations.hooks["message.dispatch"]!;
    const hostile = [
      {},
      { thread: null },
      { thread: { id: "thr_new" } },
      { experimental_submission: { pluginId: "keepgoing", data: marker("x") } },
      new Proxy({}, { get() { throw new Error("PRIVATE context error"); } }),
    ];
    for (const ctx of hostile) {
      const r = handler(ctx as never);
      assert.ok(!(r instanceof Promise), "never a Promise: a send must not wait on this plugin");
      assert.deepEqual(r, { action: "proceed" });
    }
    assert.equal(w.hostCalls.length, 0);
    assert.ok(!JSON.stringify(w.harness.inspection.logEntries).includes("PRIVATE"));
  } finally { await w.done(); }
});

test("a host plan without the asked-for limits creates and starts nothing, and claims no limits", async () => {
  const w = await world();
  try {
    w.environment.status = "ready"; w.dropLimits = true;
    const armed = await w.rpc({ action: "arm", draftKey: "draft-example", projectId: "proj_example", bounds: DEFAULT_BOUNDS, shownMode: "automatic" });
    await w.hook({ experimental_submission: { pluginId: "keepgoing", data: marker(armed.intent!) } });
    await w.turnStarts();
    const inits = w.hostCalls.filter(c => c.method === "init").map(c => hostContract.init.input.parse(c.input));
    assert.deepEqual(inits.map(i => i.dryRun), [true], "only the preview ran");
    assert.ok(!w.hostCalls.some(c => c.method === "command" && hostContract.command.input.parse(c.input).operation === "start"));
    const outcome = (await w.rpc({ action: "outcome", threadId: "thr_new" })).outcome!;
    assert.equal(outcome.state, "failed"); assert.match(outcome.message, /did not report the loop-wide limits/); assert.equal(outcome.bounds, undefined);
  } finally { await w.done(); }
});

test("new thread setup goes through the host's check of the file the CLI wrote: looptender.yaml and keepgoing.yaml pass, any other name stops it", async () => {
  for (const [cli, state] of [["looptender.yaml", "ready"], ["keepgoing.yaml", "ready"], ["other.yaml", "failed"]] as const) {
    const w = await world({ mode: "manual", cli });
    try {
      const armed = await w.rpc({ action: "arm", draftKey: "draft-example", projectId: "proj_example", bounds: DEFAULT_BOUNDS, shownMode: "manual" });
      await w.hook({ experimental_submission: { pluginId: "keepgoing", data: marker(armed.intent!) } });
      w.environment.status = "ready";
      await w.turnStarts();
      const outcome = (await w.rpc({ action: "outcome", threadId: "thr_new" })).outcome!;
      assert.equal(outcome.state, state, cli);
      const inits = w.hostCalls.filter(c => c.method === "init").length;
      if (state === "ready") {
        assert.equal(inits, 3, cli);
        const saved = await w.bb.storage.kv.get("setups.v1") as { configPath: string }[];
        assert.ok(saved.some(r => r.configPath.endsWith("/" + cli)), JSON.stringify(saved));
      } else {
        assert.equal(inits, 1, "a preview whose file has another name goes no further");
      }
    } finally { await w.done(); }
  }
});

const registeredHere = { recognized: [{ registryId: "loop_0123456789abcdef0123456789abcdef", loop: "example-coordinator", controlState: "enabled", attachable: false, reason: "fallbacks" as const }], complete: true };

test("the New thread switch creates nothing for a thread a registered loop already names", async () => {
  const w = await world({ mode: "automatic", registered: registeredHere });
  try {
    const armed = await w.rpc({ action: "arm", draftKey: "draft-registered", projectId: "proj_example", bounds: DEFAULT_BOUNDS, shownMode: "automatic" });
    await w.hook({ experimental_submission: { pluginId: "keepgoing", data: marker(armed.intent!) } });
    w.environment.status = "ready";
    await w.turnStarts();
    assert.deepEqual(w.hostCalls.filter(c => c.method === "init" || c.method === "command"), [], "no init and no start");
    const outcome = (await w.rpc({ action: "outcome", threadId: "thr_new" })).outcome!;
    assert.equal(outcome.state, "failed"); assert.match(outcome.message, /already registered for this thread/);
  } finally { await w.done(); }
});

test("Add to Looptender's preview is refused for a thread a registered loop already names", async () => {
  const w = await world({ registered: registeredHere });
  try {
    w.environment.status = "ready";
    const preview = setupResult.parse(await w.harness.behavior.callRpc("setup", { action: "preview", threadId: "thr_new", name: "example-second", task: "Fictional task for a second loop." }));
    assert.equal(preview.ok, false);
    assert.match(preview.message, /already registered for this thread.*Nothing was created/);
    assert.deepEqual(w.hostCalls.filter(c => c.method === "init"), []);
  } finally { await w.done(); }
});

test("reviewer's chain: a lost create left a registry entry whose loop is gone; an unrelated thread can still be set up, from the card and from chat", async () => {
  const gone = { recognized: [], complete: false, unreadable: [{ registryId: "loop_0123456789abcdef0123456789abcdef", kind: "missing" }] };
  const w = await world({ registered: gone, agentAdd: true });
  try {
    w.environment.status = "ready"; w.thread.status = "idle";
    const preview = setupResult.parse(await w.harness.behavior.callRpc("setup", { action: "preview", threadId: "thr_new", name: "example-unrelated", task: "Fictional task for an unrelated thread." }));
    assert.equal(preview.ok, true, "one unreadable entry never blocks setup device-wide");
    const discovered = await w.harness.behavior.callRpc("discoverAttachable", { threadId: "thr_new" }) as { recognition: typeof gone };
    assert.deepEqual(discovered.recognition, gone);
    const added = await w.harness.behavior.callAgentTool("looptender_add_this_thread", {}, { threadId: "thr_new", projectId: "proj_example" });
    assert.match(toolText(added), /^Added this thread to Looptender.*1 registered loop on this device has no files left, so it cannot act on this thread\..*looptender client status --id <id>/);
  } finally { await w.done(); }
});

test("a stopped registered loop does not make the thread supervised: setup stays available and core's own check decides", async () => {
  const w = await world({ registered: { recognized: [{ ...registeredHere.recognized[0]!, controlState: "stop requested" }], complete: true } });
  try {
    w.environment.status = "ready";
    const preview = setupResult.parse(await w.harness.behavior.callRpc("setup", { action: "preview", threadId: "thr_new", name: "example-after-stop", task: "Fictional task after a stop." }));
    assert.equal(preview.ok, true);
  } finally { await w.done(); }
});

const toolText = (r: unknown) => (r as { content: { text: string }[] }).content.map(c => c.text).join("");

test("an agent asked to add Looptender sets up, shows and starts a loop for its own thread in one call, then reports an existing loop instead of a second", async () => {
  const w = await world({ agentAdd: true });
  try {
    w.environment.status = "ready"; w.thread.status = "idle";
    await assert.rejects(w.harness.behavior.callAgentTool("looptender_add_this_thread", { threadId: "thr_someone_else" }, { threadId: "thr_new", projectId: "proj_example" }), "the tool takes no thread: it only ever adds the one it runs in");
    const first = await w.harness.behavior.callAgentTool("looptender_add_this_thread", {}, { threadId: "thr_new", projectId: "proj_example" });
    assert.match(toolText(first), /^Added this thread to Looptender as example-app-[a-z0-9]{4}\. Supervision is running \(daemon answering, control enabled\) and the thread's card shows it\. Stops for you after 40 automatic messages, or 24 hours without progress/);
    const inits = w.hostCalls.filter(c => c.method === "init").map(c => hostContract.init.input.parse(c.input));
    assert.deepEqual(inits.map(i => i.dryRun), [true, true, false]);
    for (const i of inits) { assert.equal(i.target.threadId, "thr_new"); assert.deepEqual(i.bounds, DEFAULT_BOUNDS); }
    const starts = () => w.hostCalls.filter(c => c.method === "command" && hostContract.command.input.parse(c.input).operation === "start").length;
    assert.equal(starts(), 1);
    const second = await w.harness.behavior.callAgentTool("looptender_add_this_thread", {}, { threadId: "thr_new", projectId: "proj_example" });
    assert.match(toolText(second), /^This thread is already supervised by .*\(enabled\).*Nothing was created, started or resumed/);
    assert.equal(w.hostCalls.filter(c => c.method === "init").length, 3); assert.equal(starts(), 1);
  } finally { await w.done(); }
});

test("with the setting off, an agent's request changes nothing", async () => {
  const w = await world();
  try {
    w.environment.status = "ready";
    const r = await w.harness.behavior.callAgentTool("looptender_add_this_thread", {}, { threadId: "thr_new", projectId: "proj_example" });
    assert.match(toolText(r), /^Nothing was changed: adding a thread from chat is turned off on this device/);
    assert.doesNotMatch(toolText(r), /Let a thread's agent/);
    assert.deepEqual(w.hostCalls, []);
    const context = makePluginAgentConfigurationContext({ thread: { id: "thr_new" }, project: { id: "proj_example" }, environment: { id: "env_example" }, host: { id: "host_example" } });
    const off = await w.harness.behavior.resolveAgentConfiguration(context);
    assert.deepEqual(off.tools.map(t => t.name), [], "with the setting off the tool and its instructions are not loaded into sessions");
    await w.harness.behavior.setSettings({ agentAdd: true });
    const on = await w.harness.behavior.resolveAgentConfiguration(context);
    assert.deepEqual(on.tools.map(t => t.name), ["looptender_add_this_thread"]);
  } finally { await w.done(); }
});

test("when the thread's environment is not ready the card is told that, not that the registry was unreadable", async () => {
  const w = await world();
  try {
    w.environment.status = "provisioning";
    const discovered = await w.harness.behavior.callRpc("discoverAttachable", { threadId: "thr_new" }) as { recognition: { unchecked?: string; undetermined?: number } };
    assert.equal(discovered.recognition.unchecked, "environment");
    assert.equal(discovered.recognition.undetermined, undefined);
  } finally { await w.done(); }
});
