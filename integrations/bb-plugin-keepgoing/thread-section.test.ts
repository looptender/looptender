import { test } from "node:test";
import assert from "node:assert/strict";
import { createFakePluginHost, makeThreadResponse, makeHostResponse } from "@get-bb/plugin-sdk/testing";
import { hostContract } from "./host-contract.ts";
import plugin from "./server.ts";
import { setupResult } from "./setup-contract.ts";
import { SECTION_NAME, createThreadPlacer, decidePlacement, type SectionDeps } from "./thread-section.ts";

test("placement decision: only an unsectioned, unarchived top-level thread is moved, and only when the setting is on", () => {
  const base = { enabled: true, parentThreadId: null, sectionId: null, archived: false };
  const cases: [string, Parameters<typeof decidePlacement>[0], ReturnType<typeof decidePlacement>][] = [
    ["a top-level thread with no section", base, "assign"],
    ["the setting is off", { ...base, enabled: false }, "off"],
    ["a child lane follows its parent", { ...base, parentThreadId: "thr_parent_example" }, "child"],
    ["a section the person chose is kept", { ...base, sectionId: "sec_person_example" }, "leave"],
    ["an archived thread is left alone", { ...base, archived: true }, "leave"],
  ];
  for (const [name, input, want] of cases) assert.equal(decidePlacement(input), want, name);
});

function fakeDeps(over: Partial<SectionDeps> = {}) {
  const calls: string[] = [];
  const reports: string[] = [];
  const deps: SectionDeps = {
    enabled: async () => true,
    thread: async () => ({ parentThreadId: null, sectionId: null, archived: false }),
    sections: async () => { calls.push("list"); return []; },
    createSection: async name => { calls.push(`create ${name}`); await new Promise(r => setTimeout(r, 5)); return { id: "sec_new_example" }; },
    assign: async (threadId, sectionId) => { calls.push(`assign ${threadId} ${sectionId}`); },
    report: message => { reports.push(message); },
    ...over,
  };
  return { deps, calls, reports };
}

test("the section is created once when missing, an existing one is reused, and failures are reported once and never thrown", async () => {
  const missing = fakeDeps();
  const placer = createThreadPlacer(missing.deps);
  assert.deepEqual(await Promise.all([placer.place("thr_a_example"), placer.place("thr_b_example")]), ["assign", "assign"]);
  assert.equal(missing.calls.filter(c => c.startsWith("create")).length, 1, "two setups at once create one section");
  assert.deepEqual(missing.calls.filter(c => c.startsWith("assign")).sort(), ["assign thr_a_example sec_new_example", "assign thr_b_example sec_new_example"]);

  const existing = fakeDeps({ sections: async () => [{ id: "sec_other", name: "Other", createdAt: 1 }, { id: "sec_later", name: SECTION_NAME, createdAt: 9 }, { id: "sec_first", name: SECTION_NAME, createdAt: 2 }] });
  assert.equal(await createThreadPlacer(existing.deps).place("thr_a_example"), "assign");
  assert.deepEqual(existing.calls, ["assign thr_a_example sec_first"], "the oldest section of that exact name; nothing created");

  const lane = fakeDeps({ thread: async () => ({ parentThreadId: "thr_parent_example", sectionId: null, archived: false }) });
  assert.equal(await createThreadPlacer(lane.deps).place("thr_lane_example"), "child");
  assert.deepEqual(lane.calls, [], "no section is read or made for a child lane");

  const broken = fakeDeps({ assign: async () => { throw new TypeError("refused"); } });
  const failing = createThreadPlacer(broken.deps);
  assert.equal(await failing.place("thr_a_example"), "failed");
  assert.equal(await failing.place("thr_b_example"), "failed");
  assert.equal(broken.reports.length, 1, "reported once");
  assert.match(broken.reports[0]!, /its setup is unaffected/);
});

// Through the fake host: a setup the person creates places its own thread;
// a preview, the setting turned off, or a thread already in a section does not.
async function createThrough(opts: { thread?: Partial<ReturnType<typeof makeThreadResponse>>; setting?: boolean; preview?: boolean; sections?: { id: string; name: string; createdAt: number; updatedAt: number }[] } = {}) {
  const thread = makeThreadResponse({ id: "thr_example", environmentId: "env_example", projectId: "proj_example", providerId: "codex", ...opts.thread });
  const host = makeHostResponse({ id: "host_example", status: "connected" });
  const environment = { id: "env_example", projectId: "proj_example", hostId: host.id, path: "/projects/example", isGitRepo: true, status: "ready", hostLifecycle: "active", lifecycle: { phase: "active" } };
  const agent = { adapter: "bb", provider: "codex", bbThread: thread.id };
  const state = { loop: "example-loop", target: "primary", controlState: "disabled", control: {}, window: "open", state: {}, primaryAgent: agent, targetAgent: agent, daemon: { state: "not_recorded" } };
  const { bb, harness } = createFakePluginHost({
    pluginId: "keepgoing", settings: { keepgoingPath: "keepgoing", configs: "", ...(opts.setting === undefined ? {} : { looptenderSection: opts.setting }) },
    sdk: {
      threads: { get: async () => thread, update: async (args: { threadId: string }) => ({ ...thread, ...args }) },
      environments: { get: async () => environment }, hosts: { get: async () => host },
      threadSections: { list: async () => opts.sections ?? [], create: async ({ name }: { name: string }) => ({ id: "sec_made_example", name, createdAt: 1, updatedAt: 1 }) },
    },
    experimental_callHostRpc: async ({ method, input }) => {
      if (method === "init") {
        const p = hostContract.init.input.parse(input);
        return { plan: { loop: p.name, project: p.target.project, configPath: "/private/example-loop/keepgoing.yaml", stateDir: "/private/example-loop/state", threadId: p.target.threadId, provider: p.target.provider, limits: { interval: "5m", wakeEvery: "1h", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3 } } };
      }
      const p = hostContract.command.input.parse(input);
      return { code: 0, data: p.operation === "doctor" ? { schemaVersion: 1, targetAgent: agent, checks: [{ id: "agent.primary.target", status: "ok", message: "Fixture verified" }] } : p.operation === "status" ? state : null };
    },
  });
  try {
    await plugin(bb);
    const preview = setupResult.parse(await harness.behavior.callRpc("setup", { action: "preview", threadId: thread.id, name: "example-loop", task: "Fictional task" }));
    assert.equal(preview.ok, true);
    if (!opts.preview) {
      const created = setupResult.parse(await harness.behavior.callRpc("setup", { action: "create", threadId: thread.id, ticket: preview.ticket, task: "Fictional task" }));
      assert.ok(created.record, created.message);
    }
    await new Promise(r => setTimeout(r, 50));
    return { updates: harness.sdk.callsTo("threads.update"), creates: harness.sdk.callsTo("threadSections.create") };
  } finally { await harness.lifecycle.dispose(); }
}

test("creating a setup puts its own thread in the Looptender section, creating it; nothing else moves", async () => {
  const made = await createThrough();
  assert.deepEqual(made.creates, [[{ name: SECTION_NAME }]]);
  assert.deepEqual(made.updates, [[{ threadId: "thr_example", sectionId: "sec_made_example" }]]);
  const reused = await createThrough({ sections: [{ id: "sec_existing_example", name: SECTION_NAME, createdAt: 1, updatedAt: 1 }] });
  assert.deepEqual(reused.creates, []); assert.deepEqual(reused.updates, [[{ threadId: "thr_example", sectionId: "sec_existing_example" }]]);
  for (const [name, opts] of [
    ["a preview", { preview: true }],
    ["the setting off", { setting: false }],
    ["a thread in a section the person chose", { thread: { sectionId: "sec_person_example" } }],
    ["a child lane", { thread: { parentThreadId: "thr_parent_example" } }],
  ] as const) {
    const r = await createThrough(opts);
    assert.deepEqual(r.updates, [], `${name}: no thread is moved`); assert.deepEqual(r.creates, [], `${name}: no section is made`);
  }
});
