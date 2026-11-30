import { test } from "node:test";
import assert from "node:assert/strict";
import { createFakePluginHost, makeThreadResponse, makeHostResponse } from "@get-bb/plugin-sdk/testing";
import plugin from "./server.ts";
import { hostContract } from "./host-contract.ts";
import { tooOldToContinue, tooOldToMove } from "./app-form.ts";
import { successionHolds } from "./setup-contract.ts";

// Every RPC method and action, from each kind of caller BB reports to a
// handler ("client": the app, the bb CLI and agents alike; "plugin": another
// plugin), with and without the app form's cooperative marker. The marker
// is not proof of a person; these tests pin down what it gates and that
// nothing else depends on the caller.

const SOURCE = "thr_source", DESTINATION = "thr_destination", NEW = "thr_new";
const EARLIER = "/private/earlier/looptender.yaml";
const RECORD_CONFIG = "/private/example/looptender.yaml";
const callers = [{ kind: "client" as const }, { kind: "plugin" as const, pluginId: "other-plugin" }];

/** Host operations that change something, as the fake host saw them. */
const MUTATING = new Set(["init:create", "pause", "stop", "resume", "start", "startChecks", "transfer:apply", "transfer:recover"]);

// The CLI's succession guard is looptender's decision, under the earlier
// loop's locks; the fake host answers for it. hold(dryRun, n) says whether
// the n-th init call (from 1) is refused for a predecessor hold, and which.
async function world(options: { earlier?: Record<string, unknown>; applyFails?: boolean; hold?: (dryRun: boolean, n: number) => string | undefined; tooOld?: boolean } = {}) {
  const record = { id: "record-example", threadId: SOURCE, projectId: "proj_example", environmentId: "env_example", hostId: "host_example", project: "/projects/example", provider: "codex", loop: "example-loop", configPath: RECORD_CONFIG };
  const ops: string[] = [];
  const seen: { succeedsVia?: string; transferVia?: string; everyVia: string[] } = { everyVia: [] };
  let target = SOURCE, moved = false, inits = 0;
  const earlier = options.earlier ?? { controlState: "paused", control: { enabled: true, paused: true }, state: {} };
  const host = makeHostResponse({ id: record.hostId, status: "connected" });
  const environment = { id: record.environmentId, projectId: record.projectId, hostId: host.id, path: record.project, isGitRepo: true, status: "ready", hostLifecycle: "active", lifecycle: { phase: "active" } };
  const plan = (threadId: string, name: string) => ({ loop: name, project: record.project, configPath: `/private/${name}/looptender.yaml`, stateDir: `/private/${name}/state`, threadId, provider: "codex", limits: { interval: "5m", wakeEvery: "1h", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3 } });
  const identity = (thread: string) => ({ thread, provider: "codex", project: record.projectId, environment: record.environmentId, host: record.hostId });
  const { bb, harness } = createFakePluginHost({
    pluginId: "keepgoing", settings: { looptenderPath: "/nonexistent/looptender", configs: "" },
    sdk: {
      threads: { get: async ({ threadId }: { threadId: string }) => makeThreadResponse({ id: threadId, environmentId: record.environmentId, projectId: record.projectId, providerId: "codex" }), update: async ({ threadId }: { threadId: string }) => makeThreadResponse({ id: threadId }) },
      environments: { get: async () => environment }, hosts: { get: async () => host },
      threadSections: { list: async () => [], create: async ({ name }: { name: string }) => ({ id: "sec_example", name, createdAt: 1, updatedAt: 1 }) },
    },
    experimental_callHostRpc: async ({ method, input }) => {
      if (method === "init") {
        const p = hostContract.init.input.parse(input);
        inits++;
        if (p.succeeds && options.tooOld) { ops.push("init:refused"); return { failed: { kind: "too_old" as const } }; }
        const code = p.succeeds ? options.hold?.(p.dryRun, inits) : undefined;
        if (code) { ops.push("init:refused"); return { refused: { code: "predecessor_held" as const, otherLoop: "example-earlier", successionHold: code as (typeof successionHolds)[number] } }; }
        ops.push(p.dryRun ? "init:preview" : "init:create");
        if (!p.dryRun && p.succeeds) seen.succeedsVia = p.succeedsVia ?? "(none)";
        if (p.succeeds) seen.everyVia.push(p.succeedsVia ?? "(none)");
        // Following the standard route list comes back with its routes, as init reports them.
        return { plan: { ...plan(p.target.threadId, p.name), ...(p.followStandard ? { routes: { list: "standard" as const, apply: [{ id: "route-example", model: "example-model", group: "example-group" }], handoffOn: "rate_limit" as const } } : {}) } };
      }
      if (method === "continuationCandidates") return { candidates: [{ configPath: EARLIER, loop: "example-earlier", sameProject: true, controlState: "paused", archived: false }] };
      if (method === "standardRoutes") return { available: false };
      if (method === "attachment") return { candidates: [] };
      if (method === "transfer") {
        const p = hostContract.transfer.input.parse(input);
        ops.push(`transfer:${p.operation}`);
        if (p.operation === "preview") return { code: 0, data: { schemaVersion: 1, outcome: "preview", compatibility: "compatible_metadata", applySupported: true, from: identity(target), to: identity(p.destination.threadId), configuredProvider: "codex", configuredQuotaGroup: "primary", controls: { enabled: true, paused: false, stop: false, awaitingUser: false, completed: false }, owner: SOURCE } };
        seen.transferVia = p.via ?? "(none)";
        if (options.tooOld) return { code: 2, data: null, tooOld: true as const };
        if (options.applyFails) return { code: 1, data: null };
        target = p.destination.threadId; moved = true;
        return { code: 0, data: { outcome: "applied" } };
      }
      const p = hostContract.command.input.parse(input);
      ops.push(p.operation);
      if (p.record.configPath === EARLIER) return { code: 0, data: earlier };
      const agent = { adapter: "bb", bbThread: target, provider: "codex" };
      if (p.operation === "status") return { code: 0, data: { loop: record.loop, target: "primary", primaryAgent: agent, targetAgent: agent, controlState: moved ? "awaiting user" : "enabled", control: { enabled: true, paused: false, stop: false, completed: false, awaitingUser: moved, ...(moved ? { bbTarget: target, ownership: { threadId: target, generation: 2 } } : {}) }, window: "open", state: {}, daemon: { state: "not_recorded" } } };
      if (p.operation === "doctor") return { code: 0, data: { schemaVersion: 1, targetAgent: agent, checks: [{ id: "agent.primary.target", status: "ok", message: "Fixture" }] } };
      return { code: 0, data: null };
    },
  });
  await bb.storage.kv.set("setups.v1", [record]);
  await plugin(bb);
  const call = (method: string, input: unknown, caller: (typeof callers)[number]) =>
    harness.behavior.callRpc(method, input, { experimental_caller: caller }) as Promise<{ ok?: boolean; ticket?: string; message?: string; moved?: boolean; canRecover?: boolean }>;
  return { harness, record, ops, seen, call, mutations: () => ops.filter(o => MUTATING.has(o)) };
}

type World = Awaited<ReturnType<typeof world>>;
type Row = { name: string; options?: Parameters<typeof world>[0]; run(w: World, caller: (typeof callers)[number]): Promise<{ ok?: boolean; message?: string }>; mutates: string[]; ok: boolean };

const continuePreview = (marker: boolean) => ({ action: "preview", threadId: NEW, name: "example-next", task: "Fictional task", succeeds: EARLIER, ...(marker ? { appForm: { form: "continue" } } : {}) });
const continueCreate = (ticket: string | undefined, marker: "none" | "no-ticket" | "ticket" | "other-ticket") => ({
  action: "create", threadId: NEW, task: "Fictional task", succeeds: EARLIER, ...(ticket ? { ticket } : {}),
  ...(marker === "none" ? {} : { appForm: { form: "continue", ...(marker === "ticket" ? { ticket } : marker === "other-ticket" ? { ticket: "another-ticket" } : {}) } }),
});
const transfer = (action: string, extra: Record<string, unknown> = {}) => ({ action, threadId: DESTINATION, recordId: "record-example", ...extra });

const rows: Row[] = [
  // Reads: available to every caller, marker or not.
  { name: "forThread", run: (w, c) => w.call("forThread", { threadId: SOURCE }, c).then(r => ({ ...r, ok: true })), mutates: [], ok: true },
  { name: "lineage", run: (w, c) => w.call("lineage", { threadId: SOURCE }, c).then(() => ({ ok: true })), mutates: [], ok: true },
  { name: "predecessor", run: (w, c) => w.call("predecessor", { threadId: NEW }, c).then(() => ({ ok: true })), mutates: [], ok: true },
  { name: "setup inspect", run: (w, c) => w.call("setup", { action: "inspect", threadId: NEW }, c), mutates: [], ok: true },
  { name: "setup preview (no continuation)", run: (w, c) => w.call("setup", { action: "preview", threadId: NEW, name: "example-next", task: "Fictional task" }, c), mutates: [], ok: true },
  { name: "transfer list", run: (w, c) => w.call("transfer", transfer("list"), c), mutates: [], ok: true },
  { name: "transfer preview", run: (w, c) => w.call("transfer", transfer("preview"), c), mutates: [], ok: true },
  { name: "attachment list", run: (w, c) => w.call("attachment", { action: "list", threadId: NEW }, c), mutates: [], ok: true },
  { name: "newThread check", run: (w, c) => w.call("newThread", { action: "check" }, c).then(() => ({ ok: true })), mutates: [], ok: true },
  // Actions looptender allows any caller: unchanged by this marker.
  { name: "control pause", run: (w, c) => w.call("control", { configPath: RECORD_CONFIG, managedId: "record-example", action: "pause" }, c), mutates: ["pause"], ok: true },
  { name: "control stop", run: (w, c) => w.call("control", { configPath: RECORD_CONFIG, managedId: "record-example", action: "stop" }, c), mutates: ["stop"], ok: true },
  { name: "startChecks", run: (w, c) => w.call("startChecks", { configPath: RECORD_CONFIG, managedId: "record-example" }, c), mutates: ["startChecks"], ok: true },
  { name: "setup start", run: (w, c) => w.call("setup", { action: "start", threadId: SOURCE }, c), mutates: ["start"], ok: true },
  { name: "setup create (no continuation)", run: async (w, c) => {
    const p = await w.call("setup", { action: "preview", threadId: NEW, name: "example-next", task: "Fictional task" }, c);
    return w.call("setup", { action: "create", threadId: NEW, ticket: p.ticket, task: "Fictional task" }, c);
  }, mutates: ["init:create"], ok: true },
  // Resume: never from this plugin, marker or not.
  { name: "control resume", run: (w, c) => w.call("control", { configPath: RECORD_CONFIG, managedId: "record-example", action: "resume", appForm: { form: "continue" } } as never, c).catch(() => ({ ok: false })), mutates: [], ok: false },
  // Continuing an earlier loop: the marker, bound to the ticket on create.
  { name: "continue preview without marker", run: (w, c) => w.call("setup", continuePreview(false), c), mutates: [], ok: false },
  { name: "continue preview with marker", run: (w, c) => w.call("setup", continuePreview(true), c), mutates: [], ok: true },
  ...(["none", "no-ticket", "other-ticket"] as const).map((marker): Row => ({
    name: `continue create, marker ${marker}`,
    run: async (w, c) => { const p = await w.call("setup", continuePreview(true), c); return w.call("setup", continueCreate(p.ticket, marker), c); },
    mutates: [], ok: false,
  })),
  { name: "continue create with marker for its ticket", run: async (w, c) => {
    const p = await w.call("setup", continuePreview(true), c);
    const r = await w.call("setup", continueCreate(p.ticket, "ticket"), c);
    assert.equal(w.seen.succeedsVia, "bb-plugin-form", "recorded as asked through the plugin's form, never as a person");
    assert.deepEqual([...new Set(w.seen.everyVia)], ["bb-plugin-form"], "every init --succeeds, preview and re-check included, says how it was asked");
    return r;
  }, mutates: ["init:create"], ok: true },
  // Every preview path names the earlier loop only with the plugin's attribution:
  // the takeover-off path above, the standard route list, and takeover detection.
  ...([["standard route list", { followStandard: true }], ["takeover detection", { takeover: "on" }]] as const).map(([path, extra]): Row => ({
    name: `continue preview by the ${path}, with marker`,
    run: async (w, c) => {
      const r = await w.call("setup", { ...continuePreview(true), ...extra }, c);
      assert.ok(w.seen.everyVia.length > 0, "init ran with succeeds");
      assert.deepEqual([...new Set(w.seen.everyVia)], ["bb-plugin-form"], `${path}: every init --succeeds says how it was asked`);
      return r;
    },
    mutates: [], ok: true,
  })),
  // A normal handoff: the earlier loop awaits a person because its own thread
  // set await-user. The guard allows it; the marker is still needed.
  ...([true, false]).map((marker): Row => ({
    name: `continue an own await-user handoff, marker ${marker}`,
    options: { earlier: { controlState: "awaiting user", control: { enabled: true, awaitingUser: true }, state: {} } },
    run: async (w, c) => {
      const p = await w.call("setup", continuePreview(true), c);
      return w.call("setup", continueCreate(p.ticket, marker ? "ticket" : "none"), c);
    },
    mutates: marker ? ["init:create"] : [], ok: marker,
  })),
  // Moving a loop: the marker, bound to the ticket; the destination's consent is not asserted without it.
  ...(["none", "other-ticket", "recover-form"] as const).map((marker): Row => ({
    name: `transfer apply, marker ${marker}`,
    run: async (w, c) => {
      const p = await w.call("transfer", transfer("preview"), c);
      const appForm = marker === "none" ? {} : { appForm: marker === "other-ticket" ? { form: "move", ticket: "another-ticket" } : { form: "recover" } };
      const r = await w.call("transfer", transfer("apply", { ticket: p.ticket, ...appForm }), c);
      // The ticket was not used up: the app's form can still apply it.
      const again = await w.call("transfer", transfer("apply", { ticket: p.ticket, appForm: { form: "move", ticket: p.ticket } }), c);
      assert.equal(again.moved, true, again.message);
      w.ops.splice(0);
      return r;
    },
    mutates: [], ok: false,
  })),
  { name: "transfer apply with marker for its ticket", run: async (w, c) => {
    const p = await w.call("transfer", transfer("preview"), c);
    const r = await w.call("transfer", transfer("apply", { ticket: p.ticket, appForm: { form: "move", ticket: p.ticket } }), c);
    assert.equal(w.seen.transferVia, "bb-plugin-form");
    assert.equal(r.moved, true, r.message);
    return r;
  }, mutates: ["transfer:apply"], ok: true },
  ...(["none", "no-ticket", "other-ticket", "its-recovery"] as const).map((marker): Row => ({
    name: `transfer recover, marker ${marker}`, options: { applyFails: true },
    run: async (w, c) => {
      const p = await w.call("transfer", transfer("preview"), c);
      const failed = await w.call("transfer", transfer("apply", { ticket: p.ticket, appForm: { form: "move", ticket: p.ticket } }), c) as { canRecover?: boolean; recoveryTicket?: string; message?: string };
      assert.equal(failed.canRecover, true, failed.message); assert.ok(failed.recoveryTicket);
      w.ops.splice(0);
      const appForm = { none: undefined, "no-ticket": { form: "recover" }, "other-ticket": { form: "recover", ticket: p.ticket }, "its-recovery": { form: "recover", ticket: failed.recoveryTicket } }[marker];
      const r = await w.call("transfer", transfer("recover", appForm ? { appForm } : {}), c);
      return { ...r, ok: !r.message?.includes("person's action") };
    },
    mutates: marker === "its-recovery" ? ["transfer:apply"] : [], ok: marker === "its-recovery",
  })),
];

for (const row of rows) {
  for (const caller of callers) {
    test(`${row.name}: ${caller.kind} caller`, async () => {
      const w = await world(row.options);
      try {
        const r = await row.run(w, caller);
        assert.equal(r.ok ?? true, row.ok, r.message);
        assert.deepEqual(w.mutations(), row.mutates, `host operations: ${w.ops.join(", ")}`);
        if (!row.ok && row.name.includes("marker")) assert.match(r.message ?? "", /person's action/);
      } finally { await w.harness.lifecycle.dispose(); }
    });
  }
}

// A held earlier loop that the guard refuses is not continued through the
// plugin, marker or not: the refusal is shown, nothing is created, and the
// override is never sent. Every code the guard reports is covered.
for (const code of successionHolds) {
  test(`the guard's ${code} refusal is shown and nothing is created, even with the marker`, async () => {
    const w = await world({ hold: () => code });
    try {
      const r = await w.call("setup", continuePreview(true), callers[0]) as { ok?: boolean; refused?: { code: string; successionHold?: string }; message?: string };
      assert.equal(r.ok, false); assert.equal(r.refused?.code, "predecessor_held"); assert.equal(r.refused?.successionHold, code);
      assert.match(r.message ?? "", /example-earlier/);
      assert.deepEqual(w.mutations(), []);
    } finally { await w.harness.lifecycle.dispose(); }
  });
}

test("a hold the guard reports between preview and create stops the create", async () => {
  // Calls: 1 preview, 2 the re-check just before create.
  const w = await world({ hold: (_dry, n) => n >= 2 ? "error" : undefined });
  try {
    const p = await w.call("setup", continuePreview(true), callers[0]);
    assert.equal(p.ok, true, p.message);
    const r = await w.call("setup", continueCreate(p.ticket, "ticket"), callers[0]) as { ok?: boolean; refused?: { code: string } };
    assert.equal(r.ok, false); assert.equal(r.refused?.code, "predecessor_held");
    assert.deepEqual(w.mutations(), []);
  } finally { await w.harness.lifecycle.dispose(); }
});

test("an older looptender is refused clearly for continue and move, never retried without the flag", async () => {
  const w = await world({ tooOld: true });
  try {
    const c = await w.call("setup", continuePreview(true), callers[0]);
    assert.equal(c.ok, false); assert.equal(c.message, tooOldToContinue);
    const p = await w.call("transfer", transfer("preview"), callers[0]);
    const m = await w.call("transfer", transfer("apply", { ticket: p.ticket, appForm: { form: "move", ticket: p.ticket } }), callers[0]);
    assert.equal(m.ok, false); assert.equal(m.message, tooOldToMove);
    assert.deepEqual(w.ops.filter(o => o === "transfer:apply"), ["transfer:apply"], "asked once");
    const list = await w.call("transfer", transfer("list"), callers[0]) as { choices?: { pending: boolean }[] };
    assert.equal(list.choices?.[0]?.pending, false, "no saved move request is left behind");
  } finally { await w.harness.lifecycle.dispose(); }
});
