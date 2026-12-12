import { test } from "node:test";
import assert from "node:assert/strict";
import { createAgentAdd, agentAddParams, type AgentAddDependencies } from "./agent-add.ts";
import type { SetupResult } from "./setup-contract.ts";

const ctx = { threadId: "thr_example_coordinator", projectId: "proj_example" };
const plan = { loop: "example-app-ab12", project: "/projects/example-app", configPath: "/private/example-app-ab12/looptender.yaml", stateDir: "/private/example-app-ab12/state", threadId: ctx.threadId, provider: "example-provider",
  limits: { wakeEvery: "1h", stallAfter: "30m", interval: "5m", backoff: "10m", maxNudges: 3, maxReprompts: 3, maxSends: 40, noProgressTimeout: "24h0m0s" } };
const record = { id: "rec_example", threadId: ctx.threadId, environmentId: "env_example", projectId: ctx.projectId, hostId: "host_example", project: plan.project, provider: plan.provider, configPath: plan.configPath, loop: plan.loop };

function stand(over: Partial<AgentAddDependencies> = {}) {
  const calls: string[] = [];
  const threadsAsked = new Set<string>();
  const d: AgentAddDependencies = {
    allowed: async () => true,
    thread: async id => { threadsAsked.add(id); return { projectId: "proj_example", parentThreadId: null, archived: false }; },
    listed: async id => { threadsAsked.add(id); return { loops: [], errors: 0 }; },
    recognize: async id => { threadsAsked.add(id); return { recognition: { recognized: [], complete: true } }; },
    attach: async () => { calls.push("attach"); return { ok: true, message: "attached" }; },
    project: async () => plan.project,
    setup: async (input): Promise<SetupResult> => {
      calls.push(input.action); threadsAsked.add(input.threadId);
      if (input.action === "preview") return { ok: true, message: "", ticket: "ticket-example", plan };
      if (input.action === "create") return { ok: true, message: "", record, canStart: true };
      return { ok: true, message: "started", started: true };
    },
    verify: async () => ({ daemon: "responsive", controlState: "enabled", onCard: true }),
    id: () => "ab12",
    ...over,
  };
  return { add: createAgentAdd(d), calls, threadsAsked };
}

test("fresh thread: preview, create and start once, then verified as running and on the card", async () => {
  const s = stand();
  const r = await s.add.call(ctx, {});
  assert.equal(r.outcome, "added");
  assert.deepEqual(s.calls, ["preview", "create", "start"]);
  assert.match(r.text, /example-app-ab12.*daemon answering, control enabled.*card shows it.*40 automatic messages.*24 hours/);
});

test("already enrolled: a listed loop is reported and nothing is created or started", async () => {
  const s = stand({ listed: async () => ({ loops: [{ loop: "example-coordinator", controlState: "enabled" }], errors: 0 }) });
  const r = await s.add.call(ctx, {});
  assert.equal(r.outcome, "already"); assert.deepEqual(s.calls, []);
});

test("already enrolled from the CLI: a registered, attachable loop is attached, never duplicated or started", async () => {
  const s = stand({ recognize: async () => ({ attachable: { registryId: "loop_0123456789abcdef0123456789abcdef" }, recognition: { recognized: [{ registryId: "loop_0123456789abcdef0123456789abcdef", loop: "example-coordinator", controlState: "enabled", attachable: true }], complete: true } }) });
  const r = await s.add.call(ctx, {});
  assert.equal(r.outcome, "attached"); assert.deepEqual(s.calls, ["attach"]);
  const blocked = stand({ recognize: async () => ({ recognition: { recognized: [{ registryId: "loop_0123456789abcdef0123456789abcdef", loop: "example-coordinator", attachable: false, reason: "fallbacks" }], complete: true } }) });
  assert.equal((await blocked.add.call(ctx, {})).outcome, "already"); assert.deepEqual(blocked.calls, []);
});

test("held loop: a paused or awaiting loop is reported as it is; nothing resumes, starts or renews it", async () => {
  for (const controlState of ["paused", "awaiting user", "stopped"]) {
    const s = stand({ listed: async () => ({ loops: [{ loop: "example-coordinator", controlState }], errors: 0 }) });
    const r = await s.add.call(ctx, {});
    assert.equal(r.outcome, "already"); assert.deepEqual(s.calls, []);
    assert.match(r.text, new RegExp(`\\(${controlState}\\).*a hold on it stays until a person resumes it`));
  }
});

test("partial failure: an uncertain create or start is reported with the one command to check it, and is not retried", async () => {
  const timedOut = stand({ setup: async (input): Promise<SetupResult> => {
    if (input.action === "preview") return { ok: true, message: "", ticket: "ticket-example", plan };
    if (input.action === "create") return { ok: false, message: "Creating the setup did not finish: the host did not answer within the plugin's time limit (30 s)." };
    throw new Error("start must not be reached");
  } });
  const r = await timedOut.add.call(ctx, {});
  assert.equal(r.outcome, "incomplete");
  assert.match(r.text, /not tried again.*looptender status -c "\/private\/example-app-ab12\/looptender\.yaml".*delete the directory.*Nothing was started/);

  let starts = 0;
  const unconfirmed = stand({ setup: async (input): Promise<SetupResult> => {
    if (input.action === "preview") return { ok: true, message: "", ticket: "ticket-example", plan };
    if (input.action === "create") return { ok: true, message: "", record, canStart: true };
    starts++; return { ok: false, message: "Start could not be confirmed.", started: false };
  } });
  const u = await unconfirmed.add.call(ctx, {});
  assert.equal(u.outcome, "incomplete"); assert.equal(starts, 1);
  assert.match(u.text, /could not be confirmed, and it was not tried again.*looptender status -c/);

  const notRunning = stand({ verify: async () => ({ daemon: "unavailable", controlState: "enabled", onCard: true }) });
  const v = await notRunning.add.call(ctx, {});
  assert.equal(v.outcome, "incomplete"); assert.match(v.text, /do not start it again/);

  const thrown = stand({ setup: async () => { const e = new Error("t"); e.name = "TimeoutError"; throw e; } });
  const t = await thrown.add.call(ctx, {});
  assert.equal(t.outcome, "incomplete"); assert.match(t.text, /timed out.*bb looptender status/);
});

test("a thread in another project, a lane, an archived thread and the setting off change nothing", async () => {
  const other = stand({ thread: async () => ({ projectId: "proj_other", parentThreadId: null, archived: false }) });
  assert.equal((await other.add.call(ctx, {})).outcome, "refused"); assert.deepEqual(other.calls, []);
  const lane = stand({ thread: async () => ({ projectId: "proj_example", parentThreadId: "thr_parent_example", archived: false }) });
  assert.equal((await lane.add.call(ctx, {})).outcome, "refused"); assert.deepEqual(lane.calls, []);
  const archived = stand({ thread: async () => ({ projectId: "proj_example", parentThreadId: null, archived: true }) });
  assert.equal((await archived.add.call(ctx, {})).outcome, "refused");
  const off = stand({ allowed: async () => false });
  assert.match((await off.add.call(ctx, {})).text, /a person has not let agents/); assert.deepEqual(off.calls, []);
});

test("only the calling thread is ever read or set up, and the tool takes no thread", async () => {
  const s = stand();
  await s.add.call(ctx, {});
  assert.deepEqual([...s.threadsAsked], [ctx.threadId]);
  assert.equal(agentAddParams.safeParse({ threadId: "thr_other" }).success, false);
});

test("unreadable registry or plugin references refuse instead of risking a second loop", async () => {
  const reg = stand({ recognize: async () => ({ recognition: { recognized: [], complete: false, unreadable: ["example-gone"] } }) });
  const r = await reg.add.call(ctx, {});
  assert.equal(r.outcome, "refused"); assert.match(r.text, /example-gone/); assert.deepEqual(reg.calls, []);
  const listed = stand({ listed: async () => ({ loops: [], errors: 1 }) });
  assert.equal((await listed.add.call(ctx, {})).outcome, "refused"); assert.deepEqual(listed.calls, []);
});

test("two calls at once: the second is refused while the first runs", async () => {
  let release!: () => void;
  const gate = new Promise<void>(r => { release = r; });
  const s = stand({ project: async () => { await gate; return plan.project; } });
  const first = s.add.call(ctx, {});
  const second = await s.add.call(ctx, {});
  assert.equal(second.outcome, "refused"); assert.match(second.text, /already under way/);
  release();
  assert.equal((await first).outcome, "added");
  assert.deepEqual(s.calls, ["preview", "create", "start"]);
});
