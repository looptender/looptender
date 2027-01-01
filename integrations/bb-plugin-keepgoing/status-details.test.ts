import { test } from "node:test";
import assert from "node:assert/strict";
import { createFakePluginHost } from "@get-bb/plugin-sdk/testing";
import plugin, { rpcContract } from "./server.ts";
import { diagnosticLines, dateLabel, recordsUnreadable } from "./status-details.ts";

test("status RPC projects diagnostic metadata, preserves completion under other holds and supports legacy builds", async () => {
  const record = { id: "example", loop: "example", threadId: "thr_source", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/projects/example", provider: "codex", configPath: "/private/example/keepgoing.yaml" };
  const agent = { adapter: "bb", bbThread: "thr_source", provider: "codex" };
  const base = { loop: "example", target: "fallback", controlState: "paused", control: { paused: true, completed: true }, window: "open", state: {}, primaryAgent: agent, targetAgent: { ...agent, bbThread: "thr_destination" } };
  let data: unknown = { ...base, task: "PRIVATE TASK", targetConfigured: true,
    runtime: { state: "paused", source: "control", freshness: "stale", reason: "PRIVATE REASON" },
    daemon: { state: "responsive", phase: "waiting", observedAt: "2026-01-01T00:00:00Z", nextCheckAt: "2026-01-01T00:05:00Z", dryRun: true, binaryComparison: "different", message: "PRIVATE OUTPUT" },
    state: { lastWakeAt: "0001-01-01T00:00:00Z", lastCheck: { at: "2025-12-31T23:55:00Z", target: "primary", action: "wake", outcome: "failed", reason: "PRIVATE REASON" } },
  };
  const { bb, harness } = createFakePluginHost({ pluginId: "keepgoing", settings: { configs: "", keepgoingPath: "keepgoing" },
    experimental_callHostRpc: async () => ({ code: 0, data }),
  });
  try {
    await plugin(bb); await bb.storage.kv.set("setups.v1", [record]);
    const read = async () => rpcContract.forThread.output.parse(await harness.behavior.callRpc("forThread", { threadId: record.threadId }));
    const result = await read(), loop = result.loops[0]!;
    assert.deepEqual(result.errors, []); assert.equal(loop.supervising, false);
    assert.equal(loop.controlState, "paused"); assert.equal(loop.details?.completed, true);
    assert.equal(loop.details?.targetThread, "thr_destination");
    assert.ok(!JSON.stringify(result).includes("PRIVATE"));
    const lines = diagnosticLines(loop.details, loop.target, loop.supervising).join("\n");
    assert.match(lines, /declared for this loop; project and current thread work are not independently verified/);
    assert.match(lines, /thr_destination.*not this thread/);
    assert.match(lines, /stale/); assert.match(lines, /dry run/); assert.match(lines, /build comparison different/);
    assert.match(lines, /Last recorded action: wake · failed · target primary/);
    assert.match(lines, /External scheduler health: not inspected/);
    assert.equal(dateLabel(loop.lastSendAttemptAt), "unavailable");
    for (const state of ["not_recorded", "unavailable", "skipped"]) {
      data = { ...base, daemon: { state } };
      assert.match(diagnosticLines((await read()).loops[0]?.details, "fallback", false).join("\n"), /running supervisor not confirmed/);
    }
    data = base;
    const legacy = (await read()).loops[0]!;
    assert.equal(legacy.details?.lastCheck, null); assert.equal(legacy.details?.runtime, null);
    assert.match(diagnosticLines(legacy.details, "fallback", false).join("\n"), /unavailable from this build/);
    data = { ...base, runtime: { state: 42 } };
    const invalid = await read(); assert.equal(invalid.loops.length, 0); assert.equal(invalid.errors.length, 1);
    assert.deepEqual(harness.inspection.sdk.callsTo("threads.send"), []);
  } finally { await harness.lifecycle.dispose(); }
});

test("historical dry-run, future and missing evidence never imply a successful send or healthy scheduler", () => {
  const lines = diagnosticLines({ readAt: "invalid", completed: false, targetThread: null, targetAdapter: "process", targetConfigured: false,
    runtime: { state: "unknown", source: "unavailable", freshness: "future" }, daemon: null,
    lastCheck: { at: "0001-01-01T00:00:00Z", target: "primary", action: "wake", outcome: "dry_run", dryRun: true },
  }, "primary", false).join("\n");
  assert.match(lines, /missing or disabled/); assert.match(lines, /future/); assert.match(lines, /wake · dry_run · dry run/);
  assert.match(lines, /not confirmed/); assert.match(lines, /unavailable/);
});

test("goal status excludes private fields and malformed metadata stays unavailable", async () => {
  const { goalDetails, goalLabel } = await import("./status-details.ts");
  const valid = { id: "goal_0123456789abcdef0123456789abcdef", revision: 3, state: "recorded" };
  const d = goalDetails({ ...valid, title: "PRIVATE", objectiveRefs: ["PRIVATE"] }, undefined);
  assert.deepEqual(d, { goal: valid, goalState: "recorded" });
  assert.match(goalLabel(d.goal, d.goalState), /revision 3.*not verified completion/);
  for (const bad of [{ ...valid, id: "PRIVATE" }, { ...valid, revision: -1 }, { ...valid, revision: 2**54 }, null]) {
    const result = goalDetails(bad, undefined);
    assert.equal(result.goalState, "unavailable"); assert.equal(result.goal, null);
    assert.ok(!JSON.stringify(result).includes("PRIVATE"));
  }
  assert.equal(goalDetails(valid, "PRIVATE ERROR").goalState, "unavailable");
  assert.match(goalLabel(null, goalDetails(undefined, undefined).goalState), /older CLI/);
});

test("an overdue schedule is shown with its message, and only a judged one is said to be on time", () => {
  const base = { readAt: "2030-01-01T00:00:00Z", completed: false, targetThread: "thr_example", targetAdapter: "bb", targetConfigured: true, runtime: null, daemon: null, lastCheck: null };
  const message = "no check has run for 3h10m (checks normally run every 10m): the computer may have slept, or the scheduler that runs `keepgoing tick` for this loop may have stopped";
  const overdue = diagnosticLines({ ...base, schedule: { overdue: true, judging: true, basis: "usual", message } }, "primary", true);
  assert.ok(overdue.includes("Schedule: " + message));
  const running = diagnosticLines({ ...base, schedule: { overdue: false, judging: true, basis: "usual" } }, "primary", true);
  assert.ok(running.includes("Schedule: checks are running at their usual interval"));
  for (const schedule of [{ overdue: false }, { overdue: false, judging: false }, { overdue: false, judging: true, basis: "fallback" }, { overdue: false, judging: true, basis: "usual", slept: true }]) {
    const lines = diagnosticLines({ ...base, schedule }, "primary", true);
    assert.ok(!lines.some((line) => line.startsWith("Schedule:") || line.startsWith("External scheduler health")), JSON.stringify(schedule));
  }
  const older = diagnosticLines(base, "primary", true);
  assert.ok(older.some((line) => line.startsWith("External scheduler health: not inspected")));
});

test("a loop nothing supervises shows the alarm, and one checked by ticks without a daemon says so", () => {
  const base = { readAt: "2030-01-01T00:00:00Z", completed: false, targetThread: "thr_example", targetAdapter: "bb", targetConfigured: true, runtime: null, daemon: null, lastCheck: null };
  const message = "it is on and not held, but nothing has checked it since it was enabled, resumed or moved at 2030-01-01T00:00:00Z (5h ago), and no supervisor is running it: start supervision (`looptender start -c CONFIG`, or a service), or it will send nothing";
  const never = diagnosticLines({ ...base, schedule: { overdue: true, judging: true, basis: "never_checked", message } }, "primary", true);
  assert.ok(never.includes("Schedule: " + message));
  const ticked = diagnosticLines({ ...base, schedule: { overdue: false, judging: false, checkedBy: "ticks", cadence: "10m" } }, "primary", true);
  assert.ok(ticked.includes("Schedule: checked by ticks run without a daemon (an external scheduler or by hand), about every 10m"));
  assert.ok(ticked.some((line) => line.startsWith("Daemon: unavailable from this build")));
  const recorded = diagnosticLines({ ...base, daemon: { state: "not_recorded", checkedBy: "ticks", cadence: "10m" }, schedule: { overdue: false, judging: false, checkedBy: "ticks", cadence: "10m" } }, "primary", true);
  assert.ok(recorded.includes("Daemon: not_recorded; the loop is checked by ticks run without a daemon (an external scheduler or by hand), about every 10m"), recorded.join("\n"));
  assert.ok(!recorded.some((line) => line.includes("running supervisor not confirmed") || line.startsWith("Schedule: checked by ticks")), recorded.join("\n"));
});

test("a long limit wait says why no handoff is possible and whether anyone was told", () => {
  const base = { readAt: "2030-01-01T00:00:00Z", completed: false, targetThread: "thr_example", targetAdapter: "bb", targetConfigured: true, runtime: null, daemon: null, lastCheck: null };
  const lines = diagnosticLines({ ...base, limitWait: { state: "not_subscribed", resetsAt: "2030-01-06T12:00:00Z", reason: "limit_failover_disabled", reportConfigured: false, resetIn: "5d 12h" } }, "primary", true);
  const line = lines.find((l) => l.startsWith("Long limit wait:"));
  assert.ok(line, lines.join("\n"));
  assert.match(line, /automatic handoff is off/);
  assert.match(line, /nobody was told: no report section/);
  const failed = diagnosticLines({ ...base, limitWait: { state: "report_failed", resetsAt: "2030-01-06T12:00:00Z", reportConfigured: true } }, "primary", true).find((l) => l.startsWith("Long limit wait:"));
  assert.match(failed ?? "", /delivery not confirmed/);
  assert.doesNotMatch(failed ?? "", /nobody/i);
  const held = diagnosticLines({ ...base, limitWait: { state: "not_subscribed", resetsAt: "2030-01-06T12:00:00Z", reportConfigured: false, held: "completed" } }, "primary", true).find((l) => l.startsWith("Long limit wait:"));
  assert.match(held ?? "", /recorded before the loop was held \(completed\)/);
  assert.doesNotMatch(held ?? "", /not held|nobody/i);
  assert.match(line, /in 5d 12h/);
  for (const limitWait of [null, { state: "none" }, { state: "reported", resetPassed: true }]) {
    assert.ok(!diagnosticLines({ ...base, limitWait }, "primary", true).some((l) => l.startsWith("Long limit wait:")), JSON.stringify(limitWait));
  }
});

test("limitWaitListingTag surfaces active limit waits and failover blocks for bb looptender status", async () => {
  const { limitWaitListingTag } = await import("./status-details.ts");
  const base = { readAt: "2030-01-01T00:00:00Z", completed: false, targetThread: "thr_example", targetAdapter: "bb", targetConfigured: true, runtime: null, daemon: null, lastCheck: null };
  assert.equal(
    limitWaitListingTag({ ...base, limitWait: { state: "not_subscribed", resetsAt: "2030-01-06T12:00:00Z", reason: "limit_failover_disabled", resetIn: "3d 4h" } }),
    "\tlimit=waiting (failover disabled; resets in 3d 4h)",
  );
  assert.equal(
    limitWaitListingTag({ ...base, limitWait: { state: "reported", resetsAt: "2030-01-06T12:00:00Z", reason: "limit_no_fallback", resetIn: "5h" } }),
    "\tlimit=waiting (no confirmed fallback; resets in 5h)",
  );
  assert.equal(
    limitWaitListingTag({ ...base, limitWait: { state: "not_subscribed", resetsAt: "2030-01-06T12:00:00Z", reason: "limit_refusal_unrecovered" } }),
    "\tlimit=waiting (unrecovered refusal)",
  );
  for (const limitWait of [
    null,
    { state: "none" },
    { state: "reported", resetPassed: true, reason: "limit_failover_disabled", resetIn: "3d 4h" },
    { state: "not_subscribed", held: "paused", reason: "limit_failover_disabled", resetIn: "3d 4h" },
  ]) {
    assert.equal(limitWaitListingTag({ ...base, limitWait }), "", JSON.stringify(limitWait));
  }
});

test("the build lines say what was recorded and never guess", async () => {
  const { buildSummary } = await import("./status-details.ts");
  const rt = { state: "recent", source: "state", freshness: "recent" };
  assert.deepEqual(buildSummary({ ...rt, recordedBuild: "v0.2.0-dev.ccd2310", installedBuild: "v0.2.0-dev.ccd2310", binaryComparison: "match" }),
    { running: "v0.2.0-dev.ccd2310", installed: "v0.2.0-dev.ccd2310", differs: false, text: "last check ran v0.2.0-dev.ccd2310" });
  assert.equal(buildSummary({ ...rt, recordedBuild: "v0.1.0", installedBuild: "v0.2.0", binaryComparison: "different" }).text, "last check ran v0.1.0 · installed v0.2.0");
  for (const runtime of [rt, { ...rt, installedBuild: "v0.2.0" }, null, undefined]) assert.equal(buildSummary(runtime).text, "version unknown");
  assert.equal(buildSummary({ ...rt, recordedBuild: "v0.1.0", binaryComparison: "different" }).differs, false);
  const lines = diagnosticLines({ readAt: "2026-01-01T00:00:00Z", completed: false, targetThread: null, targetAdapter: "bb", targetConfigured: true,
    runtime: { ...rt, recordedBuild: "v0.1.0", installedBuild: "v0.2.0", binaryComparison: "different" }, daemon: null, lastCheck: null }, "primary", true).join("\n");
  assert.match(lines, /Build: last check ran v0\.1\.0 · installed v0\.2\.0/);
  assert.match(diagnosticLines({ readAt: "2026-01-01T00:00:00Z", completed: false, targetThread: null, targetAdapter: "bb", targetConfigured: true, runtime: null, daemon: null, lastCheck: null }, "primary", true).join("\n"), /Build: version unknown/);
});

test("a moved loop carries its target's provider and model and a moved note, and older looptenders send neither", async () => {
  const record = { id: "example", loop: "example", threadId: "thr_source", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/projects/example", provider: "claude-code", configPath: "/private/example/keepgoing.yaml" };
  const agent = { adapter: "bb", bbThread: "thr_source", provider: "claude-code", model: "example-model" };
  const base = { loop: "example", target: "primary", controlState: "awaiting user", control: {}, window: "open", state: {}, primaryAgent: agent, targetAgent: agent, targetConfigured: true };
  let data: unknown = { ...base, moved: { held: true, text: "Moved to its new thread. Resuming it is the one action needed.", threadId: "thr_private" } };
  const { bb, harness } = createFakePluginHost({ pluginId: "keepgoing", settings: { configs: "", keepgoingPath: "keepgoing" }, experimental_callHostRpc: async () => ({ code: 0, data }) });
  try {
    await plugin(bb); await bb.storage.kv.set("setups.v1", [record]);
    const read = async () => rpcContract.forThread.output.parse(await harness.behavior.callRpc("forThread", { threadId: record.threadId })).loops[0]!;
    const moved = await read();
    assert.deepEqual(moved.details?.moved, { held: true, text: "Moved to its new thread. Resuming it is the one action needed." });
    assert.ok(!JSON.stringify(moved).includes("thr_private"));
    const lines = diagnosticLines(moved.details, moved.target, moved.supervising).join("\n");
    assert.match(lines, /Provider: claude-code · model example-model \(configured\)/);
    assert.match(lines, /Moved: Moved to its new thread/);
    data = { ...base, primaryAgent: { adapter: "bb", bbThread: "thr_source", provider: "claude-code" }, targetAgent: { adapter: "bb", bbThread: "thr_source", provider: "claude-code" } };
    const older = await read();
    assert.equal(older.details?.moved, undefined); assert.equal(older.details?.targetModel, undefined);
    assert.doesNotMatch(diagnosticLines(older.details, older.target, older.supervising).join("\n"), /Moved:/);
  } finally { await harness.lifecycle.dispose(); }
});

test("status after a move says the target is new, not that it was never checked", async () => {
  const { lastLabel } = await import("./status-details.ts");
  assert.equal(lastLabel(null, { moved: { held: true, text: "x" } }), "none yet (new target, not yet checked)");
  assert.equal(lastLabel("", { moved: {} }), "none yet (new target, not yet checked)");
  assert.equal(lastLabel(null, undefined), "never");
  assert.equal(lastLabel("idle", null), "idle");
});

test("status says how many registered loops could not be read, and how to look at them", async () => {
  const { notShownLine } = await import("./status-details.ts");
  assert.equal(notShownLine(["a", "b"], ["a", "b", "c"]), "");
  const one = notShownLine(["a", "b"], ["a"]);
  assert.match(one, /^1 registered loop could not be read here \(b\)\./); assert.match(one, /client status --id/); assert.match(one, /registry list/);
  assert.doesNotMatch(one, /configs setting/);
  const many = notShownLine(Array.from({ length: 11 }, (_, i) => `loop-${i}`), []);
  assert.match(many, /^11 registered loops could not be read here \(loop-0, .*loop-7, and 3 more\)\./);
  assert.equal(notShownLine([], ["a"]), "");
});

test("a registered loop that is not attached is a row of its own, never a footnote", async () => {
  const { registeredRow } = await import("./status-details.ts");
  const row = registeredRow("example-loop", "enabled");
  assert.deepEqual(row.split("\t").slice(0, 3), ["example-loop", "enabled", "reference=registry"]);
  assert.match(row, /not attached here/);
  assert.match(registeredRow("example-loop", undefined), /\tstate unavailable\t/);
});

test("a long control note is one short line in the listing", async () => {
  const { shortNote } = await import("./status-details.ts");
  assert.equal(shortNote("short note"), "short note");
  const cut = shortNote("word ".repeat(100));
  assert.ok(cut.length <= 120 && cut.endsWith("…") && !cut.includes("\n"));
  assert.equal(shortNote("two\nlines  here"), "two lines here");
});

test("observed sessionpipe loops project session ref, observed/wakes role, and sessionpipeWake into details and diagnostics", async () => {
  const { reasonLines } = await import("./status-details.ts");
  const record = { id: "example-sp", loop: "observed-claude-code-example", threadId: "thr_source", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/projects/example", provider: "sessionpipe", configPath: "/private/example/sp.yaml" };
  let data: unknown = {
    loop: "observed-claude-code-example",
    target: "primary",
    controlState: "enabled",
    window: "open",
    state: {},
    targetConfigured: true,
    primaryAgent: { adapter: "sessionpipe", provider: "sessionpipe", session: "claude-code:8c132906-8c3f-4814-870a-afc3d05e1d2e", observed: true, wakes: true },
    targetAgent: { adapter: "sessionpipe", provider: "sessionpipe", session: "claude-code:8c132906-8c3f-4814-870a-afc3d05e1d2e", observed: true, wakes: true },
    sessionpipeWake: { since: "2030-01-01T00:00:00Z", forSeconds: 0, held: true, outcome: "refused", code: "folder", until: "2030-01-01T01:00:00Z", text: "last wake refused: folder, next attempt after 2030-01-01T01:00:00Z or the session's next turn; nothing is sent until then" },
  };
  const { bb, harness } = createFakePluginHost({ pluginId: "keepgoing", settings: { configs: "", keepgoingPath: "keepgoing" },
    experimental_callHostRpc: async () => ({ code: 0, data }),
  });
  try {
    await plugin(bb);
    await bb.storage.kv.set("setups.v1", [record]);
    const read = async () => rpcContract.forThread.output.parse(await harness.behavior.callRpc("forThread", { threadId: record.threadId })).loops[0]!;
    const lv = await read();
    assert.equal(lv.details?.observed, true);
    assert.equal(lv.details?.observedWakes, true);
    assert.equal(lv.details?.targetSession, "claude-code:8c132906-8c3f-4814-870a-afc3d05e1d2e");
    assert.equal(lv.details?.sessionpipeWake?.code, "folder");

    const diag = diagnosticLines(lv.details, lv.target, lv.supervising).join("\n");
    assert.match(diag, /Current target: claude-code:8c132906-8c3f-4814-870a-afc3d05e1d2e \(primary\); Observed, woken only when idle/);
    assert.match(diag, /Mode: Observed, woken only when idle/);
    assert.match(diag, /Wake: last wake refused: folder/);
    assert.ok(reasonLines(lv.controlState, lv.note, lv.details).some(l => l.startsWith("Wake: last wake refused: folder")));

    data = { ...data as object, sessionpipeWake: { held: "not-a-bool" }, targetAgent: { adapter: "sessionpipe", provider: "sessionpipe", session: "claude-code:example", observed: true } };
    const malformed = await read();
    assert.ok(malformed.details?.unparsed?.includes("sessionpipeWake"));
    assert.equal(malformed.details?.observedWakes, undefined);
    assert.match(diagnosticLines(malformed.details, malformed.target, false).join("\n"), /Mode: Observed, never woken/);
  } finally { await harness.lifecycle.dispose(); }
});


test("control projection distinguishes missing, unreadable, contradictory and old omitted-false evidence", async () => {
  const record = { id: "example", loop: "example", threadId: "thr_example_control", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/projects/example", provider: "codex", configPath: "/private/example/looptender.yaml" };
  const agent = { adapter: "bb", bbThread: record.threadId };
  const base = { loop: "example", target: "primary", controlState: "enabled", window: "open", state: {}, primaryAgent: agent };
  let data: object = base, code = 0;
  const { bb, harness } = createFakePluginHost({ pluginId: "keepgoing", settings: { configs: "", keepgoingPath: "fictional-unused-program" }, experimental_callHostRpc: async () => ({ code, data }) });
  try {
    await plugin(bb); await bb.storage.kv.set("setups.v1", [record]);
    const cases = [
      { name: "missing whole control", fields: {}, uncertain: true, completion: "unavailable" },
      { name: "old omitted false", fields: { control: {} }, uncertain: false, completion: "not declared" },
      { name: "explicit false", fields: { control: { completed: false } }, uncertain: false, completion: "not declared" },
      { name: "enabled contradiction", fields: { control: { completed: true } }, uncertain: true, completion: "unavailable" },
      { name: "completed", fields: { controlState: "completed", control: { completed: true } }, uncertain: false, completion: "declared for this loop" },
      ...["stop requested", "paused", "awaiting user", "disabled"].map(controlState => ({ name: controlState, fields: { controlState, control: { completed: true } }, uncertain: false, completion: "declared for this loop" })),
      { name: "failed control read", fields: { unreadable: [{ file: "control.json", problem: "cannot_open", remedy: "Inspect the record privately." }] }, uncertain: true, completion: "unavailable", code: 1 },
      { name: "state read failure preserves control declaration", fields: { controlState: "completed", control: { completed: true }, unreadable: [{ file: "state.json", problem: "cannot_open", remedy: "Inspect the record privately." }] }, uncertain: true, completion: "declared for this loop", code: 1 },
      { name: "control missing with full malformed optional diagnostics", fields: { wait: 1, archived: 1, archiveLapsed: 1, buildFreshness: 1, noProgress: 1, deadline: 1, deadlineReached: "bad", sendAllowance: 1, sendRecord: 1, diskSpace: 1 }, uncertain: true, completion: "unavailable" },
    ];
    for (const c of cases) {
      data = { ...base, ...c.fields }; code = c.code ?? 0;
      const result = rpcContract.forThread.output.parse(await harness.behavior.callRpc("forThread", { threadId: record.threadId }));
      assert.deepEqual(result.errors, [], c.name); assert.equal(result.loops.length, 1, c.name);
      const view = result.loops[0]!;
      assert.equal(recordsUnreadable(view.details), c.uncertain, c.name);
      assert.equal(view.controlState, Reflect.get(c.fields, "controlState") ?? "enabled", c.name);
      assert.equal(view.details?.targetThread, record.threadId, c.name);
      assert.ok(diagnosticLines(view.details, view.target, view.supervising).some(line => line.startsWith(`Loop completion: ${c.completion}`)), c.name);
    }
    assert.deepEqual(harness.inspection.sdk.callsTo("threads.send"), []);
    assert.deepEqual(harness.inspection.sdk.callsTo("threads.spawn"), []);
  } finally { await harness.lifecycle.dispose(); }
});

test("disk low/critical without usable measurement provenance is explicitly unverified", async () => {
  const {diskSummary} = await import('./status-details.ts');
  const now=Date.parse('2026-01-01T00:00:00Z');
  for(const level of ['low','critical'] as const) for(const extra of [{},{source:'filesystem' as const},{source:'filesystem' as const,measuredAt:'2027-01-01T00:00:00Z'}]) {
    const text=diskSummary({disk:{level,message:'Recorded',...extra}} as Parameters<typeof diskSummary>[0],false,now);
    assert.match(text,/unverified; previously reported/);assert.ok(!text.startsWith(`State-volume disk: ${level}`));
  }
  assert.match(diskSummary({disk:{level:'low',message:'Measured',source:'filesystem',measuredAt:'2025-12-31T23:59:50Z'}} as Parameters<typeof diskSummary>[0],false,now),/^State-volume disk: low \(recent\)/);
});

test("status RPC forwards structured gitProgress and failedSince while withholding private failure reasons", async () => {
  const { checkFailureChip, checkFailureLine, detailsSchema, isCheckFailing, reasonLines } = await import("./status-details.ts");
  const record = { id: "example", loop: "example", threadId: "thr_gp", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/projects/example", provider: "codex", configPath: "/private/example/keepgoing.yaml" };
  const agent = { adapter: "bb", bbThread: "thr_gp", provider: "codex" };
  let data: object = {
    loop: "example", target: "primary", controlState: "enabled", control: { completed: false }, window: "open", primaryAgent: agent,
    runtime: { state: "check_failed", source: "last_check", freshness: "recent", reason: "PRIVATE RUNTIME REASON" },
    state: {
      failedChecks: 22, failedSince: "2026-01-01T00:04:00Z",
      lastCheck: { at: "2026-01-01T01:00:00Z", target: "primary", action: "none", outcome: "failed", reason: "PRIVATE CHECK REASON" },
    },
    gitProgress: { code: "worktree_prunable_but_present", text: "worktree 2 of `git worktree list` in the repository is marked prunable by Git but its directory still exists", fix: "If that worktree is no longer used, run `git worktree prune` in the repository." },
  };
  const { bb, harness } = createFakePluginHost({ pluginId: "keepgoing", settings: { configs: "", keepgoingPath: "fictional-unused-program" }, experimental_callHostRpc: async () => ({ code: 0, data }) });
  try {
    await plugin(bb); await bb.storage.kv.set("setups.v1", [record]);
    const read = async () => rpcContract.forThread.output.parse(await harness.behavior.callRpc("forThread", { threadId: record.threadId }));
    const view = (await read()).loops[0]!;
    assert.ok(!JSON.stringify(view).includes("PRIVATE"));
    assert.equal(checkFailureChip(view.controlState, view.details), "Checks failing (22)");
    assert.match(checkFailureLine(view.details), /Checks failing \(22 in a row since .*worktree 2 of `git worktree list`.*git worktree prune/);
    assert.ok(reasonLines(view.controlState, view.note, view.details).some(l => l.includes("worktree 2 of `git worktree list`")));

    const det = view.details!;
    assert.equal(isCheckFailing("paused", { ...det, runtime: { state: "check_failed", source: "last_check", freshness: "recent" } }), false);
    assert.equal(isCheckFailing("completed", { ...det, completed: true, runtime: { state: "check_failed", source: "last_check", freshness: "recent" } }), false);
    assert.equal(isCheckFailing("enabled", { ...det, completed: true, runtime: { state: "check_failed", source: "last_check", freshness: "recent" } }), false);

    assert.equal(detailsSchema.safeParse({ ...det, gitProgress: { code: "   ", text: "   " } }).success, false);
    for (const badGP of [{ code: 42 }, { code: "   ", text: "valid text" }, { code: "worktree_unreadable", text: "\t \n" }]) {
      data = { ...data, gitProgress: badGP };
      const malformed = (await read()).loops[0]!;
      assert.equal(malformed.details?.gitProgress, undefined);
      assert.ok(malformed.details?.unparsed?.includes("gitProgress"));
      assert.equal(checkFailureChip(malformed.controlState, malformed.details), "Checks failing (22)");
    }

    const { gitProgress: _gp, ...baseData } = data as Record<string, unknown>;
    void _gp;
    for (const badSince of ["0001-01-01T00:00:00Z", "not-a-date", "2026-01-01T00:00:00Z".padEnd(50, "0")]) {
      data = {
        ...baseData,
        state: { failedChecks: 3, failedSince: badSince, lastCheck: { at: "2026-01-01T01:00:00Z", target: "primary", action: "none", outcome: "failed" } },
      };
      const filtered = (await read()).loops[0]!;
      assert.equal(filtered.details?.failedSince, undefined, `failedSince=${badSince}`);
    }
  } finally { await harness.lifecycle.dispose(); }
});

test("usage-aware timing is one read-only status line: the owner's switch, the reserve and the newest change", async () => {
  const record = { id: "example-timing", loop: "timing-example", threadId: "thr_source", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/projects/example", provider: "sessionpipe", configPath: "/private/example/timing.yaml" };
  let data: unknown = {
    loop: "timing-example", target: "primary", controlState: "enabled", window: "open", state: {}, targetConfigured: true,
    primaryAgent: { adapter: "sessionpipe", provider: "sessionpipe", session: "claude-code:example", observed: true },
    targetAgent: { adapter: "sessionpipe", provider: "sessionpipe", session: "claude-code:example", observed: true },
    timing: { collecting: "timing: off on this device", cost: "none", warnings: [], probesPerWeek: 0, probeEvery: "", probeModel: "", routeModel: "", windows: ["seven_day"], dailyCap: 0, reserve: 0.15, ownerOff: true },
    timingChanges: [{ setting: "switch", from: "on", to: "off", caller: "bb_thread", via: "panel", at: "2030-01-02T00:00:00Z" }, { setting: "reserve", from: "0%", to: "15%", caller: "person", via: "command", at: "2030-01-01T00:00:00Z" }],
  };
  const { bb, harness } = createFakePluginHost({ pluginId: "keepgoing", settings: { configs: "", keepgoingPath: "keepgoing" },
    experimental_callHostRpc: async () => ({ code: 0, data }),
  });
  try {
    await plugin(bb);
    await bb.storage.kv.set("setups.v1", [record]);
    const read = async () => rpcContract.forThread.output.parse(await harness.behavior.callRpc("forThread", { threadId: record.threadId })).loops[0]!;
    const lv = await read();
    assert.deepEqual(lv.details?.timing, { state: "device_off", reserve: 0.15, lastChange: { setting: "switch", from: "on", to: "off", caller: "bb_thread", via: "panel", at: "2030-01-02T00:00:00Z" } });
    const diag = diagnosticLines(lv.details, lv.target, lv.supervising).join("\n");
    assert.match(diag, /Timing: off on this device by the owner's switch; this loop's own setting is kept \(reserve 15%\); last change: switch on → off by a BB thread from the panel, /);

    data = { ...data as object, timing: { ...(data as { timing: object }).timing, reserve: 0.2, ownerOff: false } };
    const on = await read();
    assert.match(diagnosticLines(on.details, on.target, on.supervising).join("\n"), /Timing: on · reserve 20%; last change: switch on → off/);

    data = { ...data as object, timing: { ...(data as { timing: object }).timing, reserve: "lots" } };
    const malformed = await read();
    assert.ok(malformed.details?.unparsed?.includes("timing"));
    assert.equal(malformed.details?.timing, undefined);

    const { timing: _dropped, timingChanges: _alsoDropped, ...rest } = data as Record<string, unknown>;
    data = rest;
    const off = await read();
    assert.doesNotMatch(diagnosticLines(off.details, off.target, off.supervising).join("\n"), /Timing:/);
  } finally { await harness.lifecycle.dispose(); }
});

test("a limit wait with no reported reset says so and gives no date", () => {
  const base = { readAt: "2030-01-01T00:00:00Z", completed: false, targetThread: "thr_example", targetAdapter: "bb", targetConfigured: true, runtime: null, daemon: null, lastCheck: null };
  const lines = diagnosticLines({ ...base, limitWait: { state: "reported", reason: "limit_no_fallback" } }, "primary", true).filter((l) => l.startsWith("Long limit wait:"));
  assert.equal(lines.length, 1);
  assert.match(lines[0]!, /no reset was reported.*tries again from time to time; a report was requested/);
  assert.doesNotMatch(lines[0]!, /resets|sends nothing/);
});
