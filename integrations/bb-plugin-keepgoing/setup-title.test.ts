import { test } from "node:test";
import assert from "node:assert/strict";
import { createSetupController, type SetupDependencies } from "./setup-controller.ts";
import type { SetupPlan, SetupRecord, SetupTarget } from "./setup-contract.ts";

const NAME = "Example Notes · Coordinator (Codex)";
const OLD = "Set up the notes repository";

function fixture() {
  const target: SetupTarget = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/work/example-notes", provider: "codex" };
  const plan: SetupPlan = { loop: "example-notes-coordinator", displayName: NAME, project: target.project, configPath: "/private/example-notes-coordinator/keepgoing.yaml", stateDir: "/private/example-notes-coordinator/state", threadId: target.threadId, provider: target.provider, limits: { interval: "5m0s", wakeEvery: "1h0m0s", stallAfter: "30m0s", backoff: "10m0s", maxNudges: 3, maxReprompts: 3 } };
  let saved: SetupRecord[] = [];
  const agent = { adapter: "bb", bbThread: target.threadId, provider: target.provider };
  const state = { target: "primary", primaryAgent: agent, targetAgent: agent, controlState: "disabled", daemon: { state: "not_recorded" } };
  const doctor = { schemaVersion: 1, targetAgent: agent, checks: [{ id: "agent.primary.target", status: "ok", message: "Verified fixture target" }] };
  const world = { title: OLD as string | undefined, renames: [] as string[], renameFails: false, remembered: {} as Record<string, string>, inits: [] as string[] };
  const d: SetupDependencies = {
    target: async () => ({ ...target }), binary: async () => "looptender",
    records: async () => saved, save: async r => { saved = r; }, guard: async () => {},
    init: async (_bin, _target, _name, _task, dry) => { world.inits.push(dry ? "preview" : "create"); return { plan: structuredClone(plan) }; },
    command: async (_bin, _record, op) => ({ code: 0, data: op === "doctor" ? doctor : op === "status" ? state : null }),
    changed: () => {},
    standardRoutes: async () => false,
    threadTitle: async () => world.title,
    renameThread: async (_id, title) => { if (world.renameFails) throw new Error("fictional failure"); world.renames.push(title); world.title = title; },
    rememberProject: async (projectId, name) => { world.remembered[projectId] = name; },
    naming: async () => ({ bbProject: "example-notes", folder: "example-notes", lane: false }),
  };
  const controller = createSetupController(d);
  const base = { threadId: target.threadId, name: plan.loop, displayName: NAME, mode: "conversation" as const };
  const preview = () => controller.call({ action: "preview", ...base });
  const create = (ticket: string | undefined, extra: Record<string, unknown> = {}) => controller.call({ action: "create", ...base, ticket, ...extra });
  return { controller, d, world, preview, create, records: () => saved };
}
const add = { appForm: { form: "add" as const } };

test("inspect reports the naming facts the form proposes a name from", async () => {
  const f = fixture();
  const r = await f.controller.call({ action: "inspect", threadId: "thr_example" });
  assert.deepEqual(r.naming, { bbProject: "example-notes", folder: "example-notes", lane: false });
});

test("create sets the thread's title when it is still the one the review showed", async () => {
  const f = fixture();
  const p = await f.preview();
  const r = await f.create(p.ticket, { ...add, title: { from: OLD, to: NAME } });
  assert.equal(r.ok, true);
  assert.deepEqual(r.title, { outcome: "set", to: NAME });
  assert.deepEqual(f.world.renames, [NAME]);
  assert.match(r.message, /The thread's title is “Example Notes · Coordinator \(Codex\)”\./);
});

test("a title changed after the review is left alone, and Try again sets it only from the form", async () => {
  const f = fixture();
  const p = await f.preview();
  f.world.title = "Renamed by a person";
  const r = await f.create(p.ticket, { ...add, title: { from: OLD, to: NAME } });
  assert.equal(r.ok, true);
  assert.equal(r.record?.loop, "example-notes-coordinator");
  assert.equal(r.title?.outcome, "changed");
  assert.deepEqual(f.world.renames, []);
  const refused = await f.controller.call({ action: "retitle", threadId: "thr_example", title: { from: "Renamed by a person", to: NAME } });
  assert.equal(refused.ok, false);
  assert.deepEqual(f.world.renames, []);
  const again = await f.controller.call({ action: "retitle", threadId: "thr_example", title: { from: "Renamed by a person", to: NAME }, ...add });
  assert.equal(again.ok, true);
  assert.equal(again.title?.outcome, "set");
  assert.deepEqual(f.world.renames, [NAME]);
});

test("a failed rename still creates the loop and says the title was not changed", async () => {
  const f = fixture();
  f.world.renameFails = true;
  const p = await f.preview();
  const r = await f.create(p.ticket, { ...add, title: { from: OLD, to: NAME } });
  assert.equal(r.ok, true);
  assert.equal(f.records().length, 1);
  assert.equal(r.title?.outcome, "failed");
  assert.match(r.message, /could not be changed; the loop was created/);
});

test("a title or project name without the form's marker, or for a continuation, creates nothing", async () => {
  const f = fixture();
  const p = await f.preview();
  const r = await f.create(p.ticket, { title: { from: OLD, to: NAME } });
  assert.equal(r.ok, false);
  assert.deepEqual(f.world.inits, ["preview"]);
  const q = await f.preview();
  const s = await f.create(q.ticket, { projectSpelling: "Example Notes" });
  assert.equal(s.ok, false);
  assert.equal(f.records().length, 0);
  assert.deepEqual(f.world.renames, []);
  assert.deepEqual(f.world.remembered, {});
});

test("the title to set must be the previewed loop name", async () => {
  const f = fixture();
  const p = await f.preview();
  const r = await f.create(p.ticket, { ...add, title: { from: OLD, to: "Something else" } });
  assert.equal(r.ok, false);
  assert.equal(f.records().length, 0);
  assert.deepEqual(f.world.renames, []);
});

test("a confirmed project spelling is remembered for the BB project", async () => {
  const f = fixture();
  const p = await f.preview();
  const r = await f.create(p.ticket, { ...add, projectSpelling: "Example notes" });
  assert.equal(r.ok, true);
  assert.deepEqual(f.world.remembered, { proj_example: "Example notes" });
  assert.equal(r.title, undefined);
});

test("retitle needs a saved loop on the thread", async () => {
  const f = fixture();
  const r = await f.controller.call({ action: "retitle", threadId: "thr_example", title: { from: OLD, to: NAME }, ...add });
  assert.equal(r.ok, false);
  assert.deepEqual(f.world.renames, []);
});
