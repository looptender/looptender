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

test("already enrolled from the CLI: a registered loop is reported and the person is pointed to Attach; the tool never attaches, duplicates or starts", async () => {
  const s = stand({ recognize: async () => ({ attachable: { registryId: "loop_0123456789abcdef0123456789abcdef" }, recognition: { recognized: [{ registryId: "loop_0123456789abcdef0123456789abcdef", loop: "example-coordinator", controlState: "enabled", attachable: true }], complete: true } }) });
  const r = await s.add.call(ctx, {});
  assert.equal(r.outcome, "already"); assert.deepEqual(s.calls, []);
  assert.match(r.text, /A person can attach it with Attach on the thread's card.*Nothing was created, attached, started or resumed/);
  const stopped = stand({ recognize: async () => ({ recognition: { recognized: [{ registryId: "loop_0123456789abcdef0123456789abcdef", loop: "example-coordinator", controlState: "stop requested", attachable: false, reason: "owner" }], complete: true } }) });
  const st = await stopped.add.call(ctx, {});
  assert.equal(st.outcome, "already"); assert.deepEqual(stopped.calls, []); assert.match(st.text, /not supervising this thread now.*from the card/);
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
  assert.match(r.text, /not tried again.*looptender status -c "\/private\/example-app-ab12\/looptender\.yaml".*registry remove --id <id>.*then delete the directory.*Nothing was started/);

  let starts = 0;
  const unconfirmed = stand({ setup: async (input): Promise<SetupResult> => {
    if (input.action === "preview") return { ok: true, message: "", ticket: "ticket-example", plan };
    if (input.action === "create") return { ok: true, message: "", record, canStart: true };
    starts++; return { ok: false, message: "Start could not be confirmed.", started: false };
  } });
  const u = await unconfirmed.add.call(ctx, {});
  assert.equal(u.outcome, "incomplete"); assert.equal(starts, 1);
  assert.match(u.text, /could not be confirmed, and it was not tried again.*looptender status -c/);

  const refusedStart = stand({ setup: async (input): Promise<SetupResult> => {
    if (input.action === "preview") return { ok: true, message: "", ticket: "ticket-example", plan };
    if (input.action === "create") return { ok: true, message: "", record, canStart: true };
    return { ok: false, message: "service install refused, nothing changed: PATH entry \"tools/bin\" is not an absolute path.", started: false, serviceRefused: true };
  } });
  const s = await refusedStart.add.call(ctx, {});
  assert.equal(s.outcome, "incomplete");
  assert.match(s.text, /its start was refused: service install refused.*"tools\/bin" is not an absolute path/);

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
  const offText = (await off.add.call(ctx, {})).text;
  assert.match(offText, /turned off on this device.*Add to Looptender on this thread's card/); assert.doesNotMatch(offText, /Let a thread's agent|setting/); assert.deepEqual(off.calls, []);
});

test("only the calling thread is ever read or set up, and the tool takes no thread", async () => {
  const s = stand();
  await s.add.call(ctx, {});
  assert.deepEqual([...s.threadsAsked], [ctx.threadId]);
  assert.equal(agentAddParams.safeParse({ threadId: "thr_other" }).success, false);
});

test("an unreadable registry entry elsewhere does not block this thread and is reported without a name; unreadable plugin references still refuse", async () => {
  const reg = stand({ recognize: async () => ({ recognition: { recognized: [], complete: false, unreadable: [{ registryId: "loop_0123456789abcdef0123456789abcdef", kind: "unknown" }] } }) });
  const r = await reg.add.call(ctx, {});
  assert.equal(r.outcome, "added"); assert.deepEqual(reg.calls, ["preview", "create", "start"]);
  assert.match(r.text, /1 registered loop on this device could not be read\. It could be for this thread\. A person can inspect one with looptender client status --id <id>/);
  assert.doesNotMatch(r.text, /registry remove/);
  const recorded = (state: "enabled" | "paused" | "stopped" | "awaiting" | "completed" | "disabled") => stand({ recognize: async () => ({ recognition: { recognized: [], complete: false, unreadable: [{ registryId: "loop_0123456789abcdef0123456789abcdef", kind: "named", loop: "example-coordinator", state }] } }) });
  for (const state of ["enabled", "paused", "stopped", "awaiting", "completed"] as const) {
    const s = recorded(state);
    assert.equal((await s.add.call(ctx, {})).outcome, "refused", state); assert.deepEqual(s.calls, [], state);
  }
  const off = await recorded("disabled").add.call(ctx, {});
  assert.equal(off.outcome, "added"); assert.match(off.text, /example-coordinator is also recorded for this thread but could not be read; it is switched off/);
  const named = stand({ recognize: async () => ({ recognition: { recognized: [], complete: false, unreadable: [{ registryId: "loop_0123456789abcdef0123456789abcdef", kind: "named", loop: "example-coordinator" }] } }) });
  const refused = await named.add.call(ctx, {});
  assert.equal(refused.outcome, "refused"); assert.deepEqual(named.calls, []); assert.match(refused.text, /example-coordinator is recorded for this thread but could not be read/);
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
