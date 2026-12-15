import { test } from "node:test";
import assert from "node:assert/strict";
import { createFakePluginHost, makeThreadResponse, makeHostResponse } from "@get-bb/plugin-sdk/testing";
import { hostContract } from "./host-contract.ts";
import plugin from "./server.ts";
import { setupResult } from "./setup-contract.ts";
import { SECTION_NAME, createThreadPlacer, decidePlacement, matchSection, sectionName, type SectionDeps } from "./thread-section.ts";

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

test("a section per project is named as the coordinator name's project part; one section is always Looptender", () => {
  const cases: [string, Parameters<typeof sectionName>[1], string][] = [
    ["BB's folder-style project name is split and capitalised", { lane: false, bbProject: "example-notes", folder: "example-notes" }, "Example Notes"],
    ["a name the person confirmed for the project wins", { lane: false, bbProject: "example-notes", remembered: "ExampleNotes" }, "ExampleNotes"],
    ["a BB name with spaces or capitals is kept", { lane: false, bbProject: "Harbor Docs", folder: "harbor-docs" }, "Harbor Docs"],
    ["no BB project: the folder", { lane: false, folder: "field_notes" }, "Field Notes"],
  ];
  for (const [name, facts, want] of cases) assert.equal(sectionName("project", facts), want, name);
  assert.equal(sectionName("project", { lane: false }), undefined, "nothing to name it from: no section");
  assert.equal(sectionName("project", undefined), undefined, "no facts: no section");
  assert.equal(sectionName("single", { lane: false, bbProject: "example-notes" }), SECTION_NAME);
  assert.equal(sectionName("single", undefined), SECTION_NAME, "one section needs no facts");
});

test("an existing section is matched exactly first, then ignoring case, spaces and hyphens, oldest first", () => {
  const sections = [
    { id: "sec_loose_new", name: "example-notes", createdAt: 9 },
    { id: "sec_loose_old", name: "EXAMPLE NOTES", createdAt: 3 },
    { id: "sec_other", name: "Harbor Docs", createdAt: 1 },
  ];
  assert.equal(matchSection(sections, "Example Notes"), "sec_loose_old");
  assert.equal(matchSection([...sections, { id: "sec_exact", name: "Example Notes", createdAt: 20 }], "Example Notes"), "sec_exact");
  assert.equal(matchSection(sections, "Example Notebook"), undefined);
  assert.equal(matchSection([{ id: "sec_under", name: "example_notes", createdAt: 1 }], "Example Notes"), undefined, "an underscore is not ignored");
});

function fakeDeps(over: Partial<SectionDeps> = {}) {
  const calls: string[] = [];
  const reports: string[] = [];
  const deps: SectionDeps = {
    mode: async () => "single",
    thread: async () => ({ parentThreadId: null, sectionId: null, archived: false }),
    facts: async () => { calls.push("facts"); return { lane: false, bbProject: "example-notes" }; },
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

  const perProject = fakeDeps({ mode: async () => "project", sections: async () => { perProject.calls.push("list"); return [{ id: "sec_looptender", name: SECTION_NAME, createdAt: 1 }, { id: "sec_notes", name: "example notes", createdAt: 2 }]; } });
  const projectPlacer = createThreadPlacer(perProject.deps);
  assert.equal(await projectPlacer.place("thr_a_example"), "assign");
  assert.deepEqual(perProject.calls, ["facts", "list", "assign thr_a_example sec_notes"], "the project's own section, matched loosely; nothing created");

  const twoProjects = fakeDeps({ mode: async () => "project", facts: async threadId => ({ lane: false, bbProject: threadId === "thr_a_example" ? "example-notes" : "harbor-docs" }) });
  assert.deepEqual(await Promise.all([createThreadPlacer(twoProjects.deps).place("thr_a_example"), createThreadPlacer(twoProjects.deps).place("thr_b_example")]), ["assign", "assign"]);
  const together = fakeDeps({ mode: async () => "project", facts: async threadId => ({ lane: false, bbProject: threadId === "thr_a_example" ? "example-notes" : "harbor-docs" }) });
  const shared = createThreadPlacer(together.deps);
  await Promise.all([shared.place("thr_a_example"), shared.place("thr_b_example"), shared.place("thr_c_example")]);
  assert.deepEqual(together.calls.filter(c => c.startsWith("create")).sort(), ["create Example Notes", "create Harbor Docs"], "one section per project, each made once");

  const off = fakeDeps({ mode: async () => "off" });
  assert.equal(await createThreadPlacer(off.deps).place("thr_a_example"), "off");
  assert.deepEqual(off.calls, [], "nothing is read or made with placement off");

  const projectLane = fakeDeps({ mode: async () => "project", thread: async () => ({ parentThreadId: "thr_parent_example", sectionId: null, archived: false }) });
  assert.equal(await createThreadPlacer(projectLane.deps).place("thr_lane_example"), "child");
  assert.deepEqual(projectLane.calls, [], "a lane's project is not even read");

  const unreadable = fakeDeps({ mode: async () => "project", facts: async () => { throw new Error("projects unavailable"); } });
  assert.equal(await createThreadPlacer(unreadable.deps).place("thr_a_example"), "failed");
  assert.deepEqual(unreadable.calls.filter(c => !c.startsWith("facts")), [], "an unreadable project moves the thread nowhere, not into the Looptender section");

  for (const facts of [undefined, { lane: false }]) {
    const nameless = fakeDeps({ mode: async () => "project", facts: async () => facts });
    assert.equal(await createThreadPlacer(nameless.deps).place("thr_a_example"), "unnamed");
    assert.deepEqual(nameless.calls, [], "no project name: no section is read, made or assigned");
  }
  const singleNoFacts = fakeDeps({ facts: async () => { throw new Error("projects unavailable"); } });
  assert.equal(await createThreadPlacer(singleNoFacts.deps).place("thr_a_example"), "assign", "one section does not read the project");

  const spellings = fakeDeps({
    mode: async () => "project",
    facts: async threadId => ({ lane: false, remembered: threadId === "thr_a_example" ? "Example Notes" : "ExampleNotes" }),
    sections: async () => [{ id: "sec_spaced", name: "Example Notes", createdAt: 1 }, { id: "sec_joined", name: "ExampleNotes", createdAt: 2 }],
  });
  const both = createThreadPlacer(spellings.deps);
  await Promise.all([both.place("thr_a_example"), both.place("thr_b_example")]);
  assert.deepEqual(spellings.calls.filter(c => c.startsWith("assign")).sort(), ["assign thr_a_example sec_spaced", "assign thr_b_example sec_joined"], "each exact name keeps its own section when placed at once");

  for (const [what, later] of [
    ["a section the person chose meanwhile", { parentThreadId: null, sectionId: "sec_person_example", archived: false }],
    ["archived meanwhile", { parentThreadId: null, sectionId: null, archived: true }],
    ["made a lane meanwhile", { parentThreadId: "thr_parent_example", sectionId: null, archived: false }],
  ] as const) {
    let reads = 0;
    const changed = fakeDeps({ thread: async () => (reads++ === 0 ? { parentThreadId: null, sectionId: null, archived: false } : later) });
    assert.notEqual(await createThreadPlacer(changed.deps).place("thr_a_example"), "assign", what);
    assert.deepEqual(changed.calls.filter(c => c.startsWith("assign")), [], `${what}: not moved`);
  }
  for (const [what, later] of [["placement turned off meanwhile", "off"], ["the choice changed meanwhile", "project"]] as const) {
    let reads = 0;
    const turned = fakeDeps({ mode: async () => (reads++ === 0 ? "single" : later) });
    assert.notEqual(await createThreadPlacer(turned.deps).place("thr_a_example"), "assign", what);
    assert.deepEqual(turned.calls.filter(c => c.startsWith("assign")), [], `${what}: not moved`);
  }

  const broken = fakeDeps({ assign: async () => { throw new TypeError("refused"); } });
  const failing = createThreadPlacer(broken.deps);
  assert.equal(await failing.place("thr_a_example"), "failed");
  assert.equal(await failing.place("thr_b_example"), "failed");
  assert.equal(broken.reports.length, 1, "reported once");
  assert.match(broken.reports[0]!, /its setup is unaffected/);
});

const REQUEST_ID = "hreq_0123456789abcdef0123456789abcdef";

async function createThrough(opts: { thread?: Partial<ReturnType<typeof makeThreadResponse>>; setting?: boolean; placement?: "project" | "single"; preview?: boolean; approval?: "approved" | "pending"; request?: { kind?: string; targetThread?: string; id?: string }; nameless?: boolean; sections?: { id: string; name: string; createdAt: number; updatedAt: number }[] } = {}) {
  const thread = makeThreadResponse({ id: "thr_example", environmentId: "env_example", projectId: "proj_example", providerId: "codex", ...opts.thread });
  const host = makeHostResponse({ id: "host_example", status: "connected" });
  const environment = { id: "env_example", projectId: "proj_example", hostId: host.id, path: opts.nameless ? "/" : "/projects/example", isGitRepo: true, status: "ready", hostLifecycle: "active", lifecycle: { phase: "active" } };
  const agent = { adapter: "bb", provider: "codex", bbThread: thread.id };
  const state = { loop: "example-loop", target: "primary", controlState: "disabled", control: {}, window: "open", state: {}, primaryAgent: agent, targetAgent: agent, daemon: { state: "not_recorded" } };
  const { bb, harness } = createFakePluginHost({
    pluginId: "keepgoing", settings: { keepgoingPath: "keepgoing", configs: "", ...(opts.setting === undefined ? {} : { looptenderSection: opts.setting }), ...(opts.placement ? { sectionPlacement: opts.placement } : {}) },
    sdk: {
      threads: { get: async () => thread, update: async (args: { threadId: string }) => ({ ...thread, ...args }) },
      environments: { get: async () => environment }, hosts: { get: async () => host },
      projects: { list: async () => { if (opts.nameless) throw new Error("projects unavailable"); return [{ id: "proj_example", name: "example-notes" }]; } },
      threadSections: { list: async () => opts.sections ?? [], create: async ({ name }: { name: string }) => ({ id: "sec_made_example", name, createdAt: 1, updatedAt: 1 }) },
    },
    experimental_callHostRpc: async ({ method, input }) => {
      if (method === "attachment" && (input as { matchThread?: boolean }).matchThread) return { recognition: { recognized: [], complete: true } };
      if (method === "init") {
        const p = hostContract.init.input.parse(input);
        return { plan: { loop: p.name, project: p.target.project, configPath: "/private/example-loop/keepgoing.yaml", stateDir: "/private/example-loop/state", threadId: p.target.threadId, provider: p.target.provider, limits: { interval: "5m", wakeEvery: "1h", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3 } } };
      }
      if (method === "handoffRequest") {
        const r = { kind: "continue", targetThread: "thr_example", id: REQUEST_ID, ...opts.request };
        return { request: { status: opts.approval ?? "pending", createdLoop: "example-notes-coordinator-r2", ...Object.fromEntries(Object.entries(r).filter(([, v]) => v !== undefined)) } };
      }
      const p = hostContract.command.input.parse(input);
      return { code: 0, data: p.operation === "doctor" ? { schemaVersion: 1, targetAgent: agent, checks: [{ id: "agent.primary.target", status: "ok", message: "Fixture verified" }] } : p.operation === "status" ? state : null };
    },
  });
  try {
    await plugin(bb);
    if (opts.approval) {
      const status = setupResult.parse(await harness.behavior.callRpc("setup", { action: "approvalStatus", threadId: thread.id, requestId: REQUEST_ID }));
      assert.equal(status.approvalRequest?.status, opts.approval, status.message);
      await new Promise(r => setTimeout(r, 50));
      return { updates: harness.sdk.callsTo("threads.update"), creates: harness.sdk.callsTo("threadSections.create") };
    }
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

test("creating a setup puts its own thread in its project's section by default, creating it; nothing else moves", async () => {
  const project = await createThrough();
  assert.deepEqual(project.creates, [[{ name: "Example Notes" }]]);
  assert.deepEqual(project.updates.filter(u => "sectionId" in (u[0] as object)), [[{ threadId: "thr_example", sectionId: "sec_made_example" }]]);
  const projectReused = await createThrough({ sections: [{ id: "sec_looptender_example", name: SECTION_NAME, createdAt: 1, updatedAt: 1 }, { id: "sec_notes_example", name: "example-notes", createdAt: 2, updatedAt: 2 }] });
  assert.deepEqual(projectReused.creates, []); assert.deepEqual(projectReused.updates.filter(u => "sectionId" in (u[0] as object)), [[{ threadId: "thr_example", sectionId: "sec_notes_example" }]]);

  const made = await createThrough({ placement: "single" });
  assert.deepEqual(made.creates, [[{ name: SECTION_NAME }]]);
  assert.deepEqual(made.updates, [[{ threadId: "thr_example", sectionId: "sec_made_example" }]]);
  const reused = await createThrough({ placement: "single", sections: [{ id: "sec_existing_example", name: SECTION_NAME, createdAt: 1, updatedAt: 1 }] });
  assert.deepEqual(reused.creates, []); assert.deepEqual(reused.updates, [[{ threadId: "thr_example", sectionId: "sec_existing_example" }]]);
  for (const [name, opts] of [
    ["a preview", { preview: true }],
    ["the setting off", { setting: false }],
    ["the setting off with a section per project chosen", { setting: false, placement: "project" }],
    ["the setting off with one section chosen", { setting: false, placement: "single" }],
    ["a thread in a section the person chose", { thread: { sectionId: "sec_person_example" } }],
    ["a child lane", { thread: { parentThreadId: "thr_parent_example" } }],
  ] as const) {
    const r = await createThrough(opts);
    assert.deepEqual(r.updates, [], `${name}: no thread is moved`); assert.deepEqual(r.creates, [], `${name}: no section is made`);
  }
});

test("a handoff the person approved puts its thread in its project's section; a pending one moves nothing", async () => {
  const approved = await createThrough({ approval: "approved" });
  assert.deepEqual(approved.creates, [[{ name: "Example Notes" }]]);
  assert.deepEqual(approved.updates, [[{ threadId: "thr_example", sectionId: "sec_made_example" }]]);
  for (const [name, opts] of [
    ["a pending request", { approval: "pending" }],
    ["an approved request with placement off", { approval: "approved", setting: false }],
    ["an approved request for a child lane", { approval: "approved", thread: { parentThreadId: "thr_parent_example" } }],
    ["an approved request for another thread", { approval: "approved", request: { targetThread: "thr_other_example" } }],
    ["an approved request naming no thread", { approval: "approved", request: { targetThread: undefined } }],
    ["an approved archive request", { approval: "approved", request: { kind: "archive" } }],
    ["an approved request in a project with no name to use", { approval: "approved", nameless: true }],
    ["an approved request of no kind", { approval: "approved", request: { kind: undefined } }],
    ["an approved status for another request id", { approval: "approved", request: { id: "hreq_ffffffffffffffffffffffffffffffff" } }],
  ] as const) {
    const r = await createThrough(opts);
    assert.deepEqual(r.updates, [], `${name}: no thread is moved`); assert.deepEqual(r.creates, [], `${name}: no section is made`);
  }
});
