import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, realpath, rm, mkdir, writeFile, readFile, access } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, delimiter } from "node:path";
import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { firstErrorLine, setupOnHost, commandOnHost, standardRoutesOnHost, execute, type Execute } from "./setup-host.ts";

// Every code the CLI's succession guard gives (control.SuccessionHold),
// written out here so dropping one from the plugin fails these tests.
const guardHoldCodes = ["unavailable", "restricted", "refused", "refusal_unrecovered", "unknown_outcome", "error", "deadline", "send_limit", "no_progress", "pending_transfer", "stopped", "paused", "completed", "waiting", "awaiting_person", "hold_origin_unknown"] as const;

// The plan from a setup that keepgoing did not refuse.
// A result the plugin must not accept: setup rejects it, or reports that the command failed.
async function failsClosed(p: Promise<unknown>, expect?: (r: unknown) => boolean): Promise<void> {
  let r: unknown;
  try { r = await p; } catch { return; }
  assert.ok(typeof r === "object" && r !== null && "failed" in r, `accepted: ${JSON.stringify(r)}`);
  if (expect) assert.ok(expect(r), `unexpected failure: ${JSON.stringify(r)}`);
}
function planned<T>(r: { plan: T } | { refused: unknown } | { noRoutes: true } | { failed: unknown }): { plan: T } {
  assert.ok("plan" in r, `refused: ${JSON.stringify(r)}`);
  return r;
}

test("host setup uses stdin, fixed flags and verified CLI output", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-plugin-")));
  try {
    const target = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: root, provider: "codex" };
    const input = { bin: "keepgoing", target, name: "example-loop", task: "Fictional private task", dryRun: true };
    const reply = { schemaVersion: 1, outcome: "preview", loop: input.name, project: root, configPath: join(root, "outside", "keepgoing.yaml"), stateDir: join(root, "outside", "state"), primary: { agent: { adapter: "bb", bbThread: target.threadId, provider: target.provider } }, fallbacks: [], limits: { wakeEvery: "1h", interval: "5m", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3, failoverOn: [] } };
    const run: Execute = async (bin, args, stdin, thread) => {
      assert.equal(bin, input.bin); assert.ok(!args.includes(input.task)); assert.equal(stdin, input.task); assert.equal(thread, target.threadId);
      assert.deepEqual(args.slice(-3), ["--task-file", "-", "--dry-run"]);
      assert.ok(!args.includes("--directory")); assert.ok(!args.includes("--fallback"));
      return { code: 0, data: reply };
    };
    const r = planned(await setupOnHost(input, undefined, run)); assert.equal(r.plan.threadId, target.threadId);
    reply.primary.agent.bbThread = "thr_wrong";
    await failsClosed(setupOnHost(input, undefined, run));
    reply.primary.agent.bbThread = target.threadId; reply.schemaVersion = 99;
    await failsClosed(setupOnHost(input, undefined, run));
    // A CLI that writes the configuration under its current name, and one
    // from before the rename, are both accepted; no other name is.
    reply.schemaVersion = 1;
    for (const name of ["looptender.yaml", "keepgoing.yaml"]) {
      reply.configPath = join(root, "outside", name);
      const r = await setupOnHost(input, undefined, run);
      assert.ok("plan" in r); assert.equal(r.plan.configPath, reply.configPath);
    }
    reply.configPath = join(root, "outside", "other.yaml");
    await failsClosed(setupOnHost(input, undefined, run));
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("loop-wide bounds travel as fixed flags and must come back in the CLI's own report", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-plugin-bounds-")));
  try {
    const target = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: root, provider: "codex" };
    const input = { bin: "keepgoing", target, name: "example-loop", task: "Fictional private task", dryRun: true, bounds: { maxSends: 40, noProgressTimeout: "24h" as const } };
    const limits: Record<string, unknown> = { wakeEvery: "1h", interval: "5m", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3, failoverOn: [], maxSends: 40, noProgressTimeout: "24h0m0s" };
    const reply = { schemaVersion: 1, outcome: "preview", loop: input.name, project: root, configPath: join(root, "outside", "keepgoing.yaml"), stateDir: join(root, "outside", "state"), primary: { agent: { adapter: "bb", bbThread: target.threadId, provider: target.provider } }, fallbacks: [], limits };
    const run: Execute = async (_bin, args, stdin) => {
      assert.ok(!args.includes(input.task)); assert.equal(stdin, input.task);
      const at = args.indexOf("--max-sends");
      assert.deepEqual(args.slice(at, at + 4), ["--max-sends", "40", "--no-progress-timeout", "24h"]);
      return { code: 0, data: reply };
    };
    const r = planned(await setupOnHost(input, undefined, run));
    assert.equal(r.plan.limits.maxSends, 40); assert.equal(r.plan.limits.noProgressTimeout, "24h0m0s");
    limits.maxSends = 400;
    await assert.rejects(setupOnHost(input, undefined, run), /loop-wide limits/);
    limits.maxSends = 40; limits.noProgressTimeout = "2h0m0s";
    await assert.rejects(setupOnHost(input, undefined, run), /loop-wide limits/);
    delete limits.maxSends; delete limits.noProgressTimeout;
    await assert.rejects(setupOnHost(input, undefined, run), /loop-wide limits/, "a CLI that ignores the flags is not accepted as bounded");
    // Without requested bounds no flag is added.
    await setupOnHost({ ...input, bounds: undefined }, undefined, async (_bin, args) => { assert.ok(!args.includes("--max-sends")); return { code: 0, data: reply }; });
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("keepgoing's structured refusal comes back as a code and a loop name, never as its own text", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-plugin-refusal-")));
  try {
    const target = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: root, provider: "codex" };
    const input = { bin: "keepgoing", target, name: "example-loop", task: "Fictional private task", dryRun: true };
    const refusal = { schemaVersion: 1, outcome: "refused", refusal: { code: "second_loop_on_session", otherLoop: "other-loop" } };
    const r = await setupOnHost(input, undefined, async () => ({ code: 1, data: refusal }));
    assert.deepEqual(r, { refused: { code: "second_loop_on_session", otherLoop: "other-loop" } });
    // Other fields the CLI may add, such as the other loop's configuration path, are dropped.
    const extra = await setupOnHost(input, undefined, async () => ({ code: 1, data: { ...refusal, refusal: { ...refusal.refusal, configPath: "/private/other/keepgoing.yaml" } } }));
    assert.deepEqual(extra, { refused: { code: "second_loop_on_session", otherLoop: "other-loop" } });
    assert.ok(!JSON.stringify(extra).includes("/private"));
    // A name that is not a loop name, an
    // unknown code, or a refusal reported with success is not believed: the
    // ordinary failure stands, and nothing from the CLI is passed on.
    for (const data of [
      { ...refusal, refusal: { ...refusal.refusal, otherLoop: "/private/other/keepgoing.yaml" } },
      { ...refusal, refusal: { ...refusal.refusal, otherLoop: "Other Loop" } },
      { ...refusal, refusal: { code: "something_else", otherLoop: "other-loop" } },
      { ...refusal, schemaVersion: 2 },
      null,
    ]) {
      await failsClosed(setupOnHost(input, undefined, async () => ({ code: 1, data })), r => !JSON.stringify(r).includes("/private") && !JSON.stringify(r).includes("Other Loop"));
    }
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("the preview's start capability is believed only as the literal true", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-plugin-startjson-")));
  try {
    const target = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: root, provider: "codex" };
    const input = { bin: "keepgoing", target, name: "example-loop", task: "Fictional private task", dryRun: true };
    const reply = (startJson: unknown) => ({ code: 0, data: { schemaVersion: 1, outcome: "preview", loop: input.name, project: root, configPath: join(root, "outside", "keepgoing.yaml"), stateDir: join(root, "outside", "state"), primary: { agent: { adapter: "bb", bbThread: target.threadId, provider: target.provider } }, fallbacks: [], limits: { wakeEvery: "1h", interval: "5m", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3, failoverOn: [] }, ...(startJson === undefined ? {} : { startJson }) } });
    assert.equal(planned(await setupOnHost(input, undefined, async () => reply(true))).plan.startJson, true);
    for (const v of [undefined, false, "true", 1, {}]) assert.equal(planned(await setupOnHost(input, undefined, async () => reply(v))).plan.startJson, undefined, String(v));
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("start passes --json only when told to, and no other command ever does from that flag", async () => {
  const record = { id: "record", threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/projects/example", provider: "codex", configPath: "/private/example/keepgoing.yaml", loop: "example-loop" };
  const argsOf = async (operation: "start" | "pause" | "resume" | "stop", json?: true) => {
    let got: string[] = [];
    await commandOnHost({ bin: "keepgoing", record, operation, json }, undefined, async (_bin, args) => { if (args[0] === operation) got = args; return { code: 0, data: null }; });
    return got;
  };
  assert.deepEqual(await argsOf("start"), ["start", "--background", "-c", record.configPath]);
  assert.deepEqual(await argsOf("start", true), ["start", "--background", "--json", "-c", record.configPath]);
  for (const op of ["pause", "resume", "stop"] as const) assert.ok(!(await argsOf(op, true)).includes("--json"), op);
});

test("host commands route to the recorded file and set the owner; no shell or takeover", async () => {
  const record = { id: "record", threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/projects/example", provider: "codex", configPath: "/private/path with spaces/keepgoing.yaml", loop: "example-loop" };
  for (const operation of ["status", "doctor", "start", "pause", "resume", "stop"] as const) {
    await commandOnHost({ bin: "keepgoing", record, operation }, undefined, async (_bin, args, input, thread) => {
      assert.equal(input, ""); assert.equal(thread, record.threadId); assert.equal(args[0], operation);
      assert.deepEqual(args.slice(-2), ["-c", record.configPath]); assert.ok(!args.includes("--take-over"));
      assert.equal(args.includes("--background"), operation === "start"); return { code: 0, data: null };
    });
  }
});

test("real local subprocess receives stdin and errors are withheld", async () => {
  const r = await execute(process.execPath, ["-e", "let input='';process.stdin.on('data',c=>input+=c);process.stdin.on('end',()=>process.stdout.write(JSON.stringify({bytes:input.length,thread:process.env.BB_THREAD_ID})))"], "Fictional task", "thr_example");
  assert.deepEqual(r, { code: 0, data: { bytes: 14, thread: "thr_example" }, emptyStdout: false, timedOut: false, stderr: "" });
  const bad = await execute(process.execPath, ["-e", "process.stderr.write('fictional-secret');process.exit(1)"], "", "thr_example");
  assert.deepEqual(bad, { code: 1, data: null, emptyStdout: true, timedOut: false, stderr: "fictional-secret" });
  // The real exit code, so a usage error (2) can be told from a failure (1).
  const usage = await execute(process.execPath, ["-e", "process.exit(2)"], "", "thr_example");
  assert.deepEqual(usage, { code: 2, data: null, emptyStdout: true, timedOut: false, stderr: "" });
  const large = await execute(process.execPath, ["-e", "process.stdout.write('x'.repeat(2**21))"], "", "thr_example");
  assert.equal(large.code, 1); assert.equal(large.data, null);
});

test("goal setup requires an explicit flag and verified preview/create goal metadata", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-goal-host-")));
  try {
    const target = { threadId: "thr_goal_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: root, provider: "codex" };
    const input = { bin: "keepgoing", target, name: "example-loop", task: "Private fictional task", dryRun: true, withGoal: true };
    const base = { schemaVersion: 1, outcome: "preview", loop: input.name, project: root, configPath: join(root, "outside", "keepgoing.yaml"), stateDir: join(root, "outside", "state"), taskPath: join(root, "outside", "task.md"), primary: { agent: { adapter: "bb", bbThread: target.threadId, provider: target.provider } }, fallbacks: [], limits: { wakeEvery: "1h", interval: "5m", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3, failoverOn: [] } };
    const goal = { promptContext: true, titleSource: "loop_name", specificationSource: "task_snapshot" };
    const summary = { id: "goal_0123456789abcdef0123456789abcdef", revision: 1, state: "recorded" };
    let data: unknown = { ...base, goal };
    const run: Execute = async (_bin, args, stdin) => {
      assert.ok(args.includes("--with-goal")); assert.ok(!args.includes(input.task)); assert.equal(stdin, input.task);
      return { code: 0, data };
    };
    const preview = planned(await setupOnHost(input, undefined, run));
    assert.equal(preview.plan.withGoal, true);
    assert.ok(!JSON.stringify(preview).includes(input.task));
    for (const bad of [undefined, { ...goal, promptContext: false }, { ...goal, record: summary }]) {
      data = { ...base, goal: bad };
      await failsClosed(setupOnHost(input, undefined, run));
    }
    data = { ...base, outcome: "created", goal: { ...goal, record: summary } };
    const created = planned(await setupOnHost({ ...input, dryRun: false }, undefined, run));
    assert.deepEqual(created.plan, preview.plan);
    data = { ...base, outcome: "created", goal };
    await failsClosed(setupOnHost({ ...input, dryRun: false }, undefined, run));
    assert.deepEqual(await setupOnHost(input, undefined, async () => ({ code: 2, data: null })), { failed: { kind: "exit", code: 2 } });
  } finally { await rm(root, { recursive: true, force: true }); }
});


test("built CLI creates the goal through the host contract without running BB", { skip: !process.env.KEEPGOING_TEST_BINARY }, async () => {
  const binary = process.env.KEEPGOING_TEST_BINARY!;
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-goal-contract-")));
  const exec = promisify(execFile);
  try {
    const project = join(root, "café 项目"); const bins = join(root, "bin"); const destination = join(root, "private-loop");
    await mkdir(project); await mkdir(bins);
    // A discovered executable is enough for init. Executing this stand-in is a
    // test failure, not a provider status response or a real model invocation.
    const trap = join(root, "unexpected-provider-call");
    await writeFile(join(bins, "bb"), `#!/bin/sh\nprintf called > '${trap}'\nexit 1\n`, { mode: 0o700 });
    const env = { ...process.env, PATH: bins + delimiter + process.env.PATH, LOOPTENDER_REGISTRY_DIR: join(root, "registry"), GIT_AUTHOR_NAME: "Example", GIT_AUTHOR_EMAIL: "example@example.com", GIT_COMMITTER_NAME: "Example", GIT_COMMITTER_EMAIL: "example@example.com" };
    await exec("git", ["init", "-q", project], { env });
    await exec("git", ["-C", project, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + join(root, "no-hooks"), "commit", "--allow-empty", "-qm", "test: initialize fixture"], { env });
    // Scope the host's normal OS-default setup destination to this fixture.
    const run: Execute = (bin, args, input, threadId) => new Promise(resolve => {
      const child = execFile(bin, [...args, "--directory", destination], { env: { ...env, BB_THREAD_ID: threadId }, timeout: 20_000, maxBuffer: 1 << 20 }, (error, stdout) => {
        let data: unknown = null; try { data = JSON.parse(stdout); } catch { /* failure remains unavailable */ }
        resolve({ code: error ? 1 : 0, data });
      });
      child.stdin?.on("error", () => {}); child.stdin?.end(input);
    });
    const target = { threadId: "thr_goal_contract", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project, provider: "codex" };
    const input = { bin: binary, target, name: "goal-contract", task: " \t\nFictional 界🙂 task.\n  Acceptance: verify the example.\n\t ", dryRun: true, withGoal: true, bounds: { maxSends: 40, noProgressTimeout: "24h" as const } };
    const preview = planned(await setupOnHost(input, undefined, run));
    await assert.rejects(access(destination));
    const created = planned(await setupOnHost({ ...input, dryRun: false }, undefined, run));
    assert.deepEqual(created.plan, preview.plan);
    // This build advertises that its start accepts --json.
    assert.equal(preview.plan.startJson, true); assert.equal(created.plan.startJson, true);
    // The real CLI accepts the bounds flags, reports them, and writes them.
    assert.equal(created.plan.limits.maxSends, 40); assert.equal(created.plan.limits.noProgressTimeout, "24h0m0s");
    // The file the CLI reports it wrote: looptender.yaml from a build after
    // v0.2.0, keepgoing.yaml from one before.
    assert.equal(created.plan.configPath, join(destination, "looptender.yaml"));
    const config = await readFile(created.plan.configPath, "utf8");
    assert.match(config, /max_sends: 40/); assert.match(config, /no_progress_timeout: 24h/);
    const goal = JSON.parse(await readFile(join(destination, "state", "goal.json"), "utf8"));
    assert.equal(goal.revisions[0].spec.title, "goal-contract");
    assert.equal(goal.revisions[0].spec.objectiveRefs[0], join(destination, "task.md"));
    assert.equal(await readFile(join(destination, "task.md"), "utf8"), input.task);
    assert.ok(!(await readFile(join(destination, "prompt.md"), "utf8")).includes(input.task));
    await assert.rejects(access(join(destination, "state", "control.json")));
    await assert.rejects(access(trap));
  } finally { await rm(root, { recursive: true, force: true }); }
});

const routesTarget = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/projects/example", provider: "codex" };

test("the standard list is offered only from the CLI's own structured answer, and only when a route could apply", async () => {
  const answer = (code: number, data: unknown): Execute => async (_bin, args, stdin, thread) => {
    assert.deepEqual(args, ["routes", "list", "--json"]); assert.equal(stdin, ""); assert.equal(thread, routesTarget.threadId);
    return { code, data };
  };
  const row = (r: Record<string, unknown> = {}) => ({ id: "fictional", provider: "codex", model: "example-large", group: "codex-large", enter: "same_conversation", disabled: false, ...r });
  const lists = (standard: unknown) => ({ schemaVersion: 1, kind: "route_lists", standard, loops: [] });
  const ask = (run: Execute) => standardRoutesOnHost({ bin: "keepgoing", target: routesTarget }, undefined, run);
  assert.deepEqual(await ask(answer(0, lists({ state: "ok", routes: [row()], can: [] }))), { available: true });
  for (const [why, code, data] of [
    ["v0.2.0 lists routes without can, and its init cannot follow the list", 0, lists({ state: "ok", routes: [row()] })],
    ["no routes", 0, lists({ state: "ok", routes: [], can: ["add"] })],
    ["only headless and new-conversation routes", 0, lists({ state: "ok", routes: [row({ enter: "headless" }), row({ enter: "new_conversation" })], can: [] })],
    ["another provider", 0, lists({ state: "ok", routes: [row({ provider: "claude-code" })], can: [] })],
    ["the loop's own usage limit", 0, lists({ state: "ok", routes: [row({ group: "codex" })], can: [] })],
    ["switched off", 0, lists({ state: "ok", routes: [row({ disabled: true })], can: [] })],
    ["missing", 0, lists({ state: "missing", routes: [], can: ["add"] })],
    ["unreadable", 0, lists({ state: "unreadable", routes: [], can: [] })],
    ["an older CLI with no routes command", 2, null],
    ["another schema", 0, { schemaVersion: 2, kind: "route_lists", standard: { state: "ok", routes: [row()], can: [] } }],
    ["a failed command", 1, lists({ state: "ok", routes: [row()], can: [] })],
  ] as const) assert.deepEqual(await ask(answer(code, data)), { available: false }, why);
  assert.deepEqual(await ask(async () => { throw new Error("no host"); }), { available: false });
});

test("following the standard list passes --routes standard and keeps only id, model and group", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-plugin-routes-")));
  try {
    const target = { ...routesTarget, project: root };
    const input = { bin: "keepgoing", target, name: "example-loop", task: "Fictional private task", dryRun: true, followStandard: true as const };
    const fallbacks = [{ id: "codex-large", target: { agent: { adapter: "bb", provider: "codex", bbThread: target.threadId, model: "example-large", group: "codex-large", workdir: "/private/fictional/workdir" }, account: "explicit_directory" } }];
    const reply: Record<string, unknown> = { schemaVersion: 1, outcome: "preview", loop: input.name, project: root, configPath: join(root, "outside", "keepgoing.yaml"), stateDir: join(root, "outside", "state"), primary: { agent: { adapter: "bb", bbThread: target.threadId, provider: target.provider } }, routes: "standard", fallbacks, limits: { wakeEvery: "1h", interval: "5m", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3, failoverOn: ["rate_limit"] } };
    let sent: string[] = [];
    const run: Execute = async (_bin, args) => { sent = args; return { code: 0, data: reply }; };
    const r = planned(await setupOnHost(input, undefined, run));
    assert.deepEqual(sent.slice(-5), ["--task-file", "-", "--routes", "standard", "--dry-run"]);
    assert.deepEqual(r.plan.routes, { list: "standard", handoffOn: "rate_limit", apply: [{ id: "codex-large", model: "example-large", group: "codex-large" }] });
    // A following setup accepts the current CLI name and the legacy name.
    for (const filename of ["looptender.yaml", "keepgoing.yaml"]) {
      reply.configPath = join(root, "outside", filename);
      const accepted = planned(await setupOnHost(input, undefined, run));
      assert.equal(accepted.plan.configPath, reply.configPath);
      assert.deepEqual(accepted.plan.routes, r.plan.routes);
    }
    reply.configPath = join(root, "outside", "other.yaml");
    await assert.rejects(setupOnHost(input, undefined, run), /Setup paths could not be verified/);
    reply.configPath = join(root, "outside", "looptender.yaml");
    assert.ok(!JSON.stringify(r.plan).includes("/private/fictional/workdir"), "no path crosses back");
    assert.ok(!JSON.stringify(r.plan).includes("explicit_directory"));
    // What was asked for must come back: routes, at least one, and handoff on.
    await failsClosed(setupOnHost(input, undefined, async () => ({ code: 0, data: { ...reply, routes: "none" } })));
    await failsClosed(setupOnHost(input, undefined, async () => ({ code: 0, data: { ...reply, limits: { ...(reply.limits as object), failoverOn: [] } } })));
    // None applies after all: said plainly, not as a failure.
    assert.deepEqual(await setupOnHost(input, undefined, async () => ({ code: 0, data: { ...reply, fallbacks: [] } })), { noRoutes: true });
    // A build that lists routes with `can` but has no init --routes refuses
    // the flag: the checked preview fails closed.
    await failsClosed(setupOnHost(input, undefined, async () => ({ code: 2, data: null })));
    // And a setup that does not follow the list may not come back following it.
    const { followStandard: _f, ...plain } = input;
    await failsClosed(setupOnHost(plain, undefined, run));
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("built CLI follows the standard route list through the host contract", { skip: !process.env.KEEPGOING_TEST_BINARY }, async () => {
  const binary = process.env.KEEPGOING_TEST_BINARY!;
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-routes-contract-")));
  const exec = promisify(execFile);
  try {
    const project = join(root, "project"); const bins = join(root, "bin"); const destination = join(root, "private-loop");
    const user = join(root, "user"); const list = join(user, "routes.yaml");
    await mkdir(project); await mkdir(bins); await mkdir(user, { mode: 0o700 });
    const trap = join(root, "unexpected-provider-call");
    await writeFile(join(bins, "bb"), `#!/bin/sh\nprintf called > '${trap}'\nexit 1\n`, { mode: 0o700 });
    await writeFile(list, "version: 1\nroutes:\n  - {id: codex-large, provider: codex, model: example-large, group: codex-large, enter: same_conversation}\n  - {id: headless-only, provider: codex, model: example-codex, group: codex-b, enter: headless}\n", { mode: 0o600 });
    const env: NodeJS.ProcessEnv = { ...process.env, PATH: bins + delimiter + process.env.PATH, LOOPTENDER_ROUTES_FILE: list, LOOPTENDER_REGISTRY_DIR: join(root, "registry"), GIT_AUTHOR_NAME: "Example", GIT_AUTHOR_EMAIL: "example@example.com", GIT_COMMITTER_NAME: "Example", GIT_COMMITTER_EMAIL: "example@example.com" };
    delete env.KEEPGOING_ROUTES_FILE; delete env.KEEPGOING_REGISTRY_DIR;
    await exec("git", ["init", "-q", project], { env });
    await exec("git", ["-C", project, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + join(root, "no-hooks"), "commit", "--allow-empty", "-qm", "test: initialize fixture"], { env });
    const run: Execute = (bin, args, input, threadId) => new Promise(resolve => {
      const extra = args[0] === "init" ? ["--directory", destination] : [];
      const child = execFile(bin, [...args, ...extra], { env: { ...env, BB_THREAD_ID: threadId }, timeout: 20_000, maxBuffer: 1 << 20 }, (error, stdout) => {
        let data: unknown = null; try { data = JSON.parse(stdout); } catch { /* unavailable */ }
        resolve({ code: error ? 1 : 0, data });
      });
      child.stdin?.on("error", () => {}); child.stdin?.end(input);
    });
    const target = { threadId: "thr_routes_contract", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project, provider: "codex" };
    assert.deepEqual(await standardRoutesOnHost({ bin: binary, target }, undefined, run), { available: true });
    const input = { bin: binary, target, name: "routes-contract", task: "Fictional task.", dryRun: true, followStandard: true as const };
    const preview = planned(await setupOnHost(input, undefined, run));
    assert.deepEqual(preview.plan.routes?.apply, [{ id: "codex-large", model: "example-large", group: "codex-large" }]);
    const created = planned(await setupOnHost({ ...input, dryRun: false }, undefined, run));
    assert.deepEqual(created.plan, preview.plan);
    assert.equal(created.plan.configPath, join(destination, "looptender.yaml"));
    const config = await readFile(created.plan.configPath, "utf8");
    assert.match(config, /routes: standard/); assert.match(config, /failover_on:\s*\n?\s*- rate_limit|failover_on: \[rate_limit\]/);
    await assert.rejects(access(join(destination, "fallbacks.yaml")));
    await assert.rejects(access(trap));
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("a takeover travels as provider and model flags and must come back in the CLI's own report", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-plugin-takeover-")));
  try {
    const target = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: root, provider: "codex" };
    const base = { schemaVersion: 1, outcome: "preview", loop: "example-loop", project: root, configPath: join(root, "outside", "looptender.yaml"), stateDir: join(root, "outside", "state"), primary: { agent: { adapter: "bb", bbThread: target.threadId, provider: target.provider } } };
    const limits = { wakeEvery: "1h", interval: "5m", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3 };
    const offered = { ...base, routes: "none", fallbacks: [], limits: { ...limits, failoverOn: [] }, newThreadOffer: { provider: "claude-code", model: "example-claude-model" } };
    const taken = { ...base, routes: "own", limits: { ...limits, failoverOn: ["rate_limit"] }, fallbacks: [{ id: "new-conversation-claude-code", target: { agent: { adapter: "bb", provider: "claude-code" } }, newThread: { provider: "claude-code", model: "example-claude-model", permission: "accept-edits", childrenFollow: true, successors: true, text: "On a usage limit on codex: a new conversation on claude-code takes over." } }] };
    let reply: unknown = offered;
    let seen: string[] = [];
    const run: Execute = async (_bin, args) => { seen = args; return { code: 0, data: reply }; };
    const input = { bin: "keepgoing", target, name: "example-loop", task: "Fictional private task", dryRun: true };
    const first = planned(await setupOnHost(input, undefined, run));
    assert.deepEqual(first.plan.takeoverOffer, { provider: "claude-code", model: "example-claude-model" }); assert.equal(first.plan.takeover, undefined);
    assert.ok(!seen.includes("--new-thread-provider"));
    reply = taken;
    const chosen = planned(await setupOnHost({ ...input, takeover: { provider: "claude-code", model: "example-claude-model" } }, undefined, run));
    const at = seen.indexOf("--new-thread-provider");
    assert.deepEqual(seen.slice(at, at + 4), ["--new-thread-provider", "claude-code", "--new-thread-model", "example-claude-model"]);
    assert.equal(chosen.plan.takeover?.provider, "claude-code"); assert.match(chosen.plan.takeover?.text ?? "", /takes over/);
    // A report with another provider, or none at all, is refused.
    await failsClosed(setupOnHost({ ...input, takeover: { provider: "codex-other", model: "example-claude-model" } }, undefined, run));
    reply = offered;
    await failsClosed(setupOnHost({ ...input, takeover: { provider: "claude-code", model: "example-claude-model" } }, undefined, run));
    reply = { ...offered, newThreadOffer: undefined };
    planned(await setupOnHost({ ...input, takeover: "none" }, undefined, run));
    const n = seen.indexOf("--new-thread-provider");
    assert.deepEqual(seen.slice(n, n + 2), ["--new-thread-provider", "none"]);
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("detection is asked for with --detect-takeover, and an older CLI that refuses it is asked again without", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-plugin-detect-")));
  try {
    const target = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: root, provider: "codex" };
    const reply = { schemaVersion: 1, outcome: "preview", loop: "example-loop", project: root, configPath: join(root, "outside", "looptender.yaml"), stateDir: join(root, "outside", "state"), primary: { agent: { adapter: "bb", bbThread: target.threadId, provider: target.provider } }, fallbacks: [], limits: { wakeEvery: "1h", interval: "5m", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3, failoverOn: [] } };
    const seen: string[][] = [];
    const old: Execute = async (_bin, args) => { seen.push(args); return args.includes("--detect-takeover") ? { code: 2, data: null, emptyStdout: true, timedOut: false } : { code: 0, data: reply }; };
    const r = planned(await setupOnHost({ bin: "keepgoing", target, name: "example-loop", task: "Fictional private task", dryRun: true, takeover: "detect" }, undefined, old));
    assert.equal(seen.length, 2); assert.ok(seen[0].includes("--detect-takeover")); assert.ok(!seen[1].includes("--detect-takeover"));
    assert.equal(r.plan.takeoverOffer, undefined);
    // Any other failure is not taken for a refusal of the flag.
    seen.length = 0;
    const failing: Execute = async (_bin, args) => { seen.push(args); return { code: 1, data: null, emptyStdout: true, timedOut: false }; };
    await failsClosed(setupOnHost({ bin: "keepgoing", target, name: "example-loop", task: "Fictional private task", dryRun: true, takeover: "detect" }, undefined, failing));
    assert.equal(seen.length, 1);

    // When takeover is "none", --new-thread-provider none is passed (no --detect-takeover),
    // and an older CLI that refuses it is retried without both flag tokens.
    seen.length = 0;
    const oldNone: Execute = async (_bin, args) => { seen.push(args); return args.includes("--new-thread-provider") ? { code: 2, data: null, emptyStdout: true, timedOut: false } : { code: 0, data: reply }; };
    const nonePlan = planned(await setupOnHost({ bin: "keepgoing", target, name: "example-loop", task: "Fictional private task", dryRun: true, takeover: "none" }, undefined, oldNone));
    assert.equal(seen.length, 2);
    assert.ok(seen[0]!.includes("--new-thread-provider") && seen[0]!.includes("none") && !seen[0]!.includes("--detect-takeover"));
    assert.ok(!seen[1]!.includes("--new-thread-provider") && !seen[1]!.includes("none"));
    assert.equal(nonePlan.plan.takeoverOffer, undefined);
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("a failed command is reported as what happened: timed out, exited with a line, already exists, or an answer not understood", async () => {
  const target = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: tmpdir(), provider: "codex" };
  const input = { bin: "keepgoing", target, name: "example-loop", task: "Fictional private task", dryRun: true };
  const run = (r: { code: number; data?: unknown; timedOut?: boolean; stderr?: string }): Execute => async () => ({ data: null, ...r });
  assert.deepEqual(await setupOnHost(input, undefined, run({ code: 1, timedOut: true })), { failed: { kind: "timeout", seconds: 20 } });
  // Warnings come first on stderr; the line that says why it failed is the first that is not one.
  assert.deepEqual(await setupOnHost(input, undefined, run({ code: 1, stderr: "warning: loop other-loop (/p/other.yaml) is enabled\nwarning: single route\ninit: no usable provider\nmore" })), { failed: { kind: "exit", code: 1, line: "init: no usable provider" } });
  assert.deepEqual(await setupOnHost(input, undefined, run({ code: 2, stderr: "" })), { failed: { kind: "exit", code: 2 } });
  assert.deepEqual(await setupOnHost(input, undefined, run({ code: 1, stderr: "init: setup directory /p/example-loop already exists" })), { failed: { kind: "exists", line: "init: setup directory /p/example-loop already exists" } });
  assert.deepEqual(await setupOnHost(input, undefined, run({ code: 0, data: { schemaVersion: 7 }, stderr: "" })), { failed: { kind: "output" } });
  assert.equal(firstErrorLine("warning: a\nbad\u0007\u001b thing"), "bad   thing", "control characters become spaces");
  assert.equal(firstErrorLine("x".repeat(500)).length, 200);
  assert.equal(firstErrorLine("warning: only a warning"), "");
  assert.equal(firstErrorLine(undefined), "");
});

test("an existing directory is 'exists'; 'files may already exist' is a possible write; the home directory is masked", async () => {
  const target = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: tmpdir(), provider: "codex" };
  const input = { bin: "keepgoing", target, name: "example-loop", task: "Fictional private task", dryRun: false };
  const run = (stderr: string): Execute => async () => ({ code: 1, data: null, stderr });
  assert.deepEqual(await setupOnHost(input, undefined, run("init: mkdir /p/loops/example-loop: file exists")), { failed: { kind: "exists", line: "init: mkdir /p/loops/example-loop: file exists" } });
  assert.deepEqual(await setupOnHost(input, undefined, run("init: could not write JSON result; setup files may already exist")), { failed: { kind: "written", line: "init: could not write JSON result; setup files may already exist" } });
  const home = (await import("node:os")).homedir();
  assert.equal(firstErrorLine(`warning: x\ninit: cannot read ${home}/private/task.md`), "init: cannot read ~/private/task.md");
});

test("setupOnHost passes --succeeds without BB_THREAD_ID, records it as asked through the plugin, and surfaces init warnings", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-succeeds-host-")));
  try {
    const target = { threadId: "thr_next_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: root, provider: "codex" };
    const oldConfig = "/private/example-old/looptender.yaml";
    const reply = { schemaVersion: 1, outcome: "created", loop: "example-old-2", project: root, configPath: join(root, "outside", "looptender.yaml"), stateDir: join(root, "outside", "state"), primary: { agent: { adapter: "bb", bbThread: target.threadId, provider: target.provider } }, fallbacks: [], limits: { wakeEvery: "1h", interval: "5m", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3, failoverOn: [] } };
    const seenThreads: string[] = [];
    let seenArgs: string[] = [];
    const run: Execute = async (_bin, args, _stdin, thread) => {
      seenThreads.push(thread);
      if (args[0] === "init") seenArgs = args;
      return { code: 0, data: reply, stderr: "init: warning: the succession was not recorded: fictional reason\n" };
    };
    const r = await setupOnHost({ bin: "keepgoing", target, name: "example-old-2", task: "Continue example", dryRun: false, succeeds: oldConfig }, undefined, run);
    assert.equal(seenThreads[0], "");
    const idx = seenArgs.indexOf("--succeeds");
    assert.ok(idx > 0 && seenArgs[idx + 1] === oldConfig);
    // Recorded as asked through the plugin, never as a person's.
    assert.equal(seenArgs[seenArgs.indexOf("--succeeds-via") + 1], "bb-plugin");
    await setupOnHost({ bin: "keepgoing", target, name: "example-old-2", task: "Continue example", dryRun: false, succeeds: oldConfig, succeedsVia: "bb-plugin-form" }, undefined, run);
    assert.equal(seenArgs[seenArgs.indexOf("--succeeds-via") + 1], "bb-plugin-form");
    assert.ok("plan" in r);
    assert.deepEqual(r.warnings, ["init: warning: the succession was not recorded: fictional reason"]);
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("continuationCandidatesOnHost lists and sorts same-project active loops first", async () => {
  const { continuationCandidatesOnHost } = await import("./setup-host.ts");
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-cont-")));
  const project = join(root, "example-project");
  await mkdir(project);
  try {
    const target = { threadId: "thr_new", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project, provider: "codex" };
    const statuses: Record<string, unknown> = {
      "/p/other.yaml": { loop: "other-loop", controlState: "paused", naming: { displayName: "Other Work", project: "other-project" } },
      "/p/arch.yaml": { loop: "arch-loop", controlState: "awaiting user", archived: { at: "2026-01-01T00:00:00Z" }, naming: { displayName: "Archived Work", project: "example-project" } },
      "/p/same.yaml": { loop: "same-loop", controlState: "paused", naming: { displayName: "Same Project Work", project: "example-project" } },
      "/p/superseded.yaml": { loop: "old-loop", controlState: "superseded", naming: { displayName: "Old Work", project: "example-project" } },
    };
    const run: Execute = async (_bin, args) => {
      if (args[0] === "registry") return { code: 0, data: { entries: [{ loop: "other-loop", configPath: "/p/other.yaml" }, { loop: "arch-loop", configPath: "/p/arch.yaml" }] } };
      if (args[0] === "status") {
        const cfg = args[args.indexOf("-c") + 1]!;
        return { code: 0, data: statuses[cfg] };
      }
      return { code: 1, data: null };
    };
    const res = await continuationCandidatesOnHost({ bin: "keepgoing", target, extraPaths: ["/p/same.yaml", "/p/superseded.yaml"] }, undefined, run);
    assert.deepEqual(res.candidates.map(c => c.loop), ["same-loop", "other-loop", "arch-loop"]);
    assert.equal(res.candidates[0]!.sameProject, true);
    assert.equal(res.candidates[0]!.archived, false);
    assert.equal(res.candidates[2]!.archived, true);

    // When configPath is specified, only that loop is probed — never unrelated loops.
    const probed: string[][] = [];
    const trackingRun: Execute = async (bin, args, stdin, threadId, signal) => {
      probed.push(args);
      return run(bin, args, stdin, threadId, signal);
    };
    const singleExtra = await continuationCandidatesOnHost({ bin: "keepgoing", target, extraPaths: ["/p/same.yaml", "/p/superseded.yaml"], configPath: "/p/same.yaml" }, undefined, trackingRun);
    assert.deepEqual(singleExtra.candidates.map(c => c.loop), ["same-loop"]);
    assert.deepEqual(probed, [["status", "--json", "-c", "/p/same.yaml"]]);

    probed.length = 0;
    const singleReg = await continuationCandidatesOnHost({ bin: "keepgoing", target, extraPaths: ["/p/same.yaml"], configPath: "/p/other.yaml" }, undefined, trackingRun);
    assert.deepEqual(singleReg.candidates.map(c => c.loop), ["other-loop"]);
    assert.deepEqual(probed, [["registry", "list", "--private", "--json"], ["status", "--json", "-c", "/p/other.yaml"]]);

    probed.length = 0;
    const unknown = await continuationCandidatesOnHost({ bin: "keepgoing", target, extraPaths: ["/p/same.yaml"], configPath: "/p/unknown.yaml" }, undefined, trackingRun);
    assert.deepEqual(unknown.candidates, []);
    assert.deepEqual(probed, [["registry", "list", "--private", "--json"]]);

    probed.length = 0;
    const superseded = await continuationCandidatesOnHost({ bin: "keepgoing", target, extraPaths: ["/p/same.yaml", "/p/superseded.yaml"], configPath: "/p/superseded.yaml" }, undefined, trackingRun);
    assert.deepEqual(superseded.candidates, []);
    assert.deepEqual(probed, [["status", "--json", "-c", "/p/superseded.yaml"]]);
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("startServiceOnHost installs user service + enables on macOS/Linux, and falls back to start --background when unsupported", async () => {
  const { startServiceOnHost } = await import("./setup-host.ts");
  const record = { id: "record", threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/projects/example", provider: "codex", configPath: "/private/example/looptender.yaml", loop: "example-loop" };

  // 1. Supported platform: service install + enable + registry add
  const seen: string[][] = [];
  const res = await startServiceOnHost({ bin: "keepgoing", record, enable: true, json: true }, undefined, async (_bin, args, _in, thread) => {
    assert.equal(thread, record.threadId);
    seen.push(args);
    if (args[0] === "service") return { code: 0, data: { backend: "launchd", registration: "loaded" } };
    if (args[0] === "enable") return { code: 0, data: null };
    if (args[0] === "registry") return { code: 0, data: { entries: [{ id: "loop_0123456789abcdef0123456789abcdef" }] } };
    return { code: 1, data: null };
  });
  assert.equal(res.code, 0);
  assert.equal(res.method, "service");
  assert.deepEqual(res.data, { schemaVersion: 1, outcome: "started" });
  assert.deepEqual(seen.map(a => a[0]), ["service", "enable", "registry"]);

  // 2. Unsupported platform (e.g. Windows): falls back cleanly to start --background
  const fallbackSeen: string[][] = [];
  const fb = await startServiceOnHost({ bin: "keepgoing", record, enable: true, json: true }, undefined, async (_bin, args) => {
    fallbackSeen.push(args);
    if (args[0] === "service") return { code: 1, data: null, stderr: "service: user-service management currently supports macOS GUI LaunchAgents and Linux systemd user services; use start or an external scheduler on this platform\n" };
    if (args[0] === "start") return { code: 0, data: { schemaVersion: 1, outcome: "started" } };
    if (args[0] === "registry") return { code: 0, data: { entries: [{ id: "loop_0123456789abcdef0123456789abcdef" }] } };
    return { code: 1, data: null };
  });
  assert.equal(fb.code, 0);
  assert.equal(fb.method, "background");
  assert.deepEqual(fallbackSeen.map(a => a[0]), ["service", "start", "registry"]);

  // 3. Ownership / preflight failure on service install: fails closed without enabling or falling back
  const failSeen: string[][] = [];
  const failed = await startServiceOnHost({ bin: "keepgoing", record, enable: true, json: true }, undefined, async (_bin, args) => {
    failSeen.push(args);
    return { code: 1, data: null, stderr: "service: ownership mismatch" };
  });
  assert.equal(failed.code, 1);
  assert.deepEqual(failSeen.map(a => a[0]), ["service"]);

  // 4. enable: false (Start checks on already-enabled loop) skips enable
  const checksSeen: string[][] = [];
  const checks = await startServiceOnHost({ bin: "keepgoing", record, enable: false }, undefined, async (_bin, args) => {
    checksSeen.push(args);
    if (args[0] === "service") return { code: 0, data: { backend: "launchd", registration: "loaded" } };
    if (args[0] === "registry") return { code: 0, data: { entries: [{ id: "loop_0123456789abcdef0123456789abcdef" }] } };
    return { code: 1, data: null };
  });
  assert.equal(checks.code, 0);
  assert.deepEqual(checksSeen.map(a => a[0]), ["service", "registry"]);

  // 5. already recorded with no responding daemon: removes and reinstalls cleanly
  const reSeen: string[][] = [];
  let installAttempts = 0;
  const re = await startServiceOnHost({ bin: "keepgoing", record, enable: false }, undefined, async (_bin, args) => {
    reSeen.push([args[0]!, args[1] ?? ""]);
    if (args[0] === "service" && args[1] === "install") {
      installAttempts++;
      return installAttempts === 1
        ? { code: 1, data: null, stderr: "service: already recorded; use status or remove before reinstalling\n" }
        : { code: 0, data: { backend: "launchd", registration: "loaded" } };
    }
    if (args[0] === "status") return { code: 0, data: { daemon: { state: "not_recorded" } } };
    if (args[0] === "service" && args[1] === "remove") return { code: 0, data: { registration: "absent" } };
    if (args[0] === "registry") return { code: 0, data: { entries: [{ id: "loop_0123456789abcdef0123456789abcdef" }] } };
    return { code: 1, data: null };
  });
  assert.equal(re.code, 0);
  assert.equal(re.method, "service");
  assert.deepEqual(reSeen, [["service", "install"], ["status", "--json"], ["service", "remove"], ["service", "install"], ["registry", "reconcile"]]);

  // 6. already recorded with responsive daemon: does not remove
  const liveSeen: string[][] = [];
  const live = await startServiceOnHost({ bin: "keepgoing", record, enable: false }, undefined, async (_bin, args) => {
    liveSeen.push([args[0]!, args[1] ?? ""]);
    if (args[0] === "service" && args[1] === "install") return { code: 1, data: null, stderr: "service: already recorded; use status or remove before reinstalling\n" };
    if (args[0] === "status") return { code: 0, data: { daemon: { state: "responsive" } } };
    return { code: 1, data: null };
  });
  assert.equal(live.code, 1);
  assert.deepEqual(liveSeen, [["service", "install"], ["status", "--json"]]);

  // 6b. already recorded when status --json fails: fails closed without removing
  const errSeen: string[][] = [];
  const statusErr = await startServiceOnHost({ bin: "keepgoing", record, enable: false }, undefined, async (_bin, args) => {
    errSeen.push([args[0]!, args[1] ?? ""]);
    if (args[0] === "service" && args[1] === "install") return { code: 1, data: null, stderr: "service: already recorded; use status or remove before reinstalling\n" };
    if (args[0] === "status") return { code: 1, data: null };
    return { code: 1, data: null };
  });
  assert.equal(statusErr.code, 1);
  assert.deepEqual(errSeen, [["service", "install"], ["status", "--json"]]);

  // 7. enable failure rolls back by calling service remove
  const rbSeen: string[][] = [];
  const rb = await startServiceOnHost({ bin: "keepgoing", record, enable: true }, undefined, async (_bin, args) => {
    rbSeen.push([args[0]!, args[1] ?? ""]);
    if (args[0] === "service" && args[1] === "install") return { code: 0, data: { backend: "launchd", registration: "loaded" } };
    if (args[0] === "enable") return { code: 1, data: null, stderr: "enable refused: loop other-loop already supervises this thread's session\n" };
    if (args[0] === "service" && args[1] === "remove") return { code: 0, data: { registration: "absent" } };
    return { code: 1, data: null };
  });
  assert.equal(rb.code, 1);
  assert.deepEqual(rbSeen, [["service", "install"], ["enable", "-c"], ["service", "remove"]]);
});

test("built CLI and plugin agree at the 1 MiB UTF-8 stdin boundary without invoking BB", { skip: !process.env.KEEPGOING_TEST_BINARY }, async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "looptender-task-boundary-")));
  const exec = promisify(execFile);
  try {
    const project = join(root, "project"); const bins = join(root, "bin"); let destination = join(root, "setup");
    const trap = join(root, "unexpected-bb");
    await mkdir(project); await mkdir(bins);
    await writeFile(join(bins, "bb"), `#!/bin/sh\nprintf called > '${trap}'\nexit 1\n`, { mode: 0o700 });
    const env = { ...process.env, PATH: bins + delimiter + process.env.PATH, LOOPTENDER_REGISTRY_DIR: join(root, "registry"), GIT_AUTHOR_NAME: "Example", GIT_AUTHOR_EMAIL: "example@example.com", GIT_COMMITTER_NAME: "Example", GIT_COMMITTER_EMAIL: "example@example.com" };
    await exec("git", ["init", "-q", project], { env });
    await exec("git", ["-C", project, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + join(root, "no-hooks"), "commit", "--allow-empty", "-qm", "test: initialize fixture"], { env });
    const target = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project, provider: "codex" };
    let called = 0;
    const run: Execute = (bin, args, input, threadId) => new Promise(resolve => {
      called++;
      const child = execFile(bin, [...args, "--directory", destination], { env: { ...env, BB_THREAD_ID: threadId }, timeout: 20_000, maxBuffer: 1 << 20 }, (error, stdout, stderr) => {
        let data: unknown = null; try { data = JSON.parse(stdout); } catch { /* unavailable */ }
        resolve({ code: error ? 1 : 0, data, stderr });
      });
      child.stdin?.on("error", () => {}); child.stdin?.end(input);
    });
    for (const [index, task] of ["a".repeat(1048576), "界".repeat(349525) + "x", "🙂".repeat(262144), " " + "界".repeat(349524) + "\n\t "].entries()) {
      destination = join(root, `setup-${index}`);
      const request = { bin: process.env.KEEPGOING_TEST_BINARY!, target, name: "task-boundary", task, dryRun: true, withGoal: true };
      const preview = planned(await setupOnHost(request, undefined, run));
      await assert.rejects(access(destination));
      const created = planned(await setupOnHost({ ...request, dryRun: false }, undefined, run));
      assert.deepEqual(created.plan, preview.plan);
      assert.ok((await readFile(join(destination, "task.md"))).equals(Buffer.from(task, "utf8")), "created task snapshot must equal the entire input");
      destination = join(root, `refused-${index}`);
      const before = called;
      await assert.rejects(setupOnHost({ bin: process.env.KEEPGOING_TEST_BINARY!, target, name: "task-boundary", task: task + "x", dryRun: true }, undefined, run), /1048576/);
      assert.equal(called, before, "plugin rejects before invoking the CLI");
      const cli = await run(process.env.KEEPGOING_TEST_BINARY!, ["init", "--non-interactive", "--json", "--name", "task-boundary", "--agent", "bb", "--thread", target.threadId, "--provider", target.provider, "--project", project, "--task-file", "-", "--with-goal"], task + "x", target.threadId);
      assert.notEqual(cli.code, 0); assert.match(cli.stderr!, /stdin task exceeds 1 MiB/);
      await assert.rejects(access(destination));
    }
    await assert.rejects(access(destination)); await assert.rejects(access(trap));
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("a refusal to continue a held loop comes back as its code, loop and hold; the override flag is never passed", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-plugin-succession-")));
  try {
    const target = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: root, provider: "codex" };
    const input = { bin: "keepgoing", target, name: "example-next", task: "Fictional private task", dryRun: true, succeeds: "/private/example-prev/looptender.yaml" };
    const seen: string[][] = [];
    for (const successionHold of guardHoldCodes) {
      const data = { schemaVersion: 1, outcome: "refused", refusal: { code: "predecessor_held", otherLoop: "example-prev", successionHold, configPath: "/private/example-prev/looptender.yaml" } };
      const r = await setupOnHost(input, undefined, async (_bin, args) => { seen.push(args); return { code: 1, data }; });
      assert.deepEqual(r, { refused: { code: "predecessor_held", otherLoop: "example-prev", successionHold } });
      assert.ok(!JSON.stringify(r).includes("/private"));
    }
    // A code from a newer looptender is still a refusal, not a failed setup.
    const unknown = await setupOnHost(input, undefined, async () => ({ code: 1, data: { schemaVersion: 1, outcome: "refused", refusal: { code: "predecessor_held", otherLoop: "example-prev", successionHold: "example_future_hold" } } }));
    assert.deepEqual(unknown, { refused: { code: "predecessor_held", otherLoop: "example-prev", successionHold: "example_future_hold" } });
    // A code that is not code-shaped (text, a path) is not believed.
    for (const successionHold of ["Some Text", "/private/example", ""]) {
      const odd = await setupOnHost(input, undefined, async () => ({ code: 1, data: { schemaVersion: 1, outcome: "refused", refusal: { code: "predecessor_held", otherLoop: "example-prev", successionHold } } }));
      assert.ok(!("refused" in odd), successionHold);
    }
    for (const dryRun of [true, false]) await setupOnHost({ ...input, dryRun }, undefined, async (_bin, args) => { seen.push(args); return { code: 1, data: null }; }).catch(() => undefined);
    assert.ok(seen.length > 0 && seen.every(a => a.includes("--succeeds") && !a.some(x => /accept-predecessor-hold/.test(x))));
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("setupOnHost: a CLI that refuses --succeeds-via is reported as too old and never asked again without it", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-succeeds-old-")));
  try {
    const target = { threadId: "thr_next_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: root, provider: "codex" };
    const calls: string[][] = [];
    const run: Execute = async (_bin, args) => { calls.push(args); return { code: 2, data: null, emptyStdout: true, timedOut: false }; };
    const r = await setupOnHost({ bin: "keepgoing", target, name: "example-next", task: "Continue example", dryRun: true, succeeds: "/private/example-old/looptender.yaml", succeedsVia: "bb-plugin-form", takeover: "none" }, undefined, run);
    assert.deepEqual(r, { failed: { kind: "too_old" } });
    assert.ok(calls.length >= 1 && calls.every(a => a.includes("--succeeds-via")), "every call carried --succeeds-via");
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("a decisions record travels only as the person's choice, and must come back as asked", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-decisions-host-")));
  try {
    const target = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: root, provider: "codex" };
    const path = "/private/example/decisions/release-prep.md";
    const base = { schemaVersion: 1, outcome: "preview", loop: "example-loop", project: root, configPath: join(root, "outside", "looptender.yaml"), stateDir: join(root, "outside", "state"), primary: { agent: { adapter: "bb", bbThread: target.threadId, provider: target.provider } }, fallbacks: [], limits: { wakeEvery: "1h", interval: "5m", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3, failoverOn: [] } };
    let reply: Record<string, unknown> = {};
    let seen: string[] = [];
    const run: Execute = async (_bin, args) => { seen = args; return { code: 0, data: reply }; };
    const plain = { bin: "keepgoing", target, name: "example-loop", task: "Fictional private task", dryRun: true };
    const continuing = { ...plain, succeeds: "/private/example-old/looptender.yaml" };
    const flags = () => seen.filter(a => a.includes("decisions-record") || a === path);
    // Create: both flags, reported as created at that path.
    reply = { ...base, decisionsRecord: { path, source: "created" } };
    const created = planned(await setupOnHost({ ...plain, decisionsRecord: { path, create: true } }, undefined, run));
    assert.deepEqual(flags(), ["--decisions-record", path, "--create-decisions-record"]);
    assert.deepEqual(created.plan.decisionsRecord, { path, source: "created" });
    // Name an existing file: one flag, reported as named.
    reply = { ...base, decisionsRecord: { path, source: "named" } };
    planned(await setupOnHost({ ...plain, decisionsRecord: { path, create: false } }, undefined, run));
    assert.deepEqual(flags(), ["--decisions-record", path]);
    // Reported otherwise: not believed.
    for (const r of [{ path: "/private/example/other.md", source: "named" }, { path, source: "created" }, undefined]) {
      reply = { ...base, ...(r ? { decisionsRecord: r } : {}) };
      await failsClosed(setupOnHost({ ...plain, decisionsRecord: { path, create: false } }, undefined, run));
    }
    // Decline a carried-over record: the flag, and nothing reported.
    reply = { ...base };
    planned(await setupOnHost({ ...continuing, decisionsRecord: "decline" }, undefined, run));
    assert.deepEqual(flags(), ["--no-decisions-record"]);
    reply = { ...base, decisionsRecord: { path, source: "inherited", from: "example-old" } };
    await failsClosed(setupOnHost({ ...continuing, decisionsRecord: "decline" }, undefined, run));
    // Not chosen: no flag; a reported record is believed only when carried over.
    reply = { ...base };
    planned(await setupOnHost(plain, undefined, run));
    assert.deepEqual(flags(), []);
    reply = { ...base, decisionsRecord: { path, source: "created" } };
    await failsClosed(setupOnHost(plain, undefined, run));
    reply = { ...base, decisionsRecord: { path, source: "inherited", from: "example-old" } };
    await failsClosed(setupOnHost(plain, undefined, run));
    assert.equal(planned(await setupOnHost(continuing, undefined, run)).plan.decisionsRecord?.source, "inherited");
  } finally { await rm(root, { recursive: true, force: true }); }
});

test("setupOnHost passes --display-name, verifies matching CLI JSON, and stays compatible with older CLIs", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "kg-setup-display-")));
  try {
    const target = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: root, provider: "acp-antigravity" };
    const base = { schemaVersion: 1, outcome: "preview", loop: "example-coordinator", project: root, configPath: join(root, "outside", "looptender.yaml"), stateDir: join(root, "outside", "state"), primary: { agent: { adapter: "bb", bbThread: target.threadId, provider: target.provider } }, fallbacks: [], limits: { wakeEvery: "1h", interval: "5m", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3, failoverOn: [] } };
    let seen: string[] = [];
    let reply: Record<string, unknown> = {};
    const run: Execute = async (_bin, args) => { seen = args; return { code: 0, data: reply }; };
    const displayName = "Example · COORDINATOR (Antigravity)";

    // Matching CLI JSON reports displayName.
    reply = { ...base, displayName };
    const ok = planned(await setupOnHost({ bin: "looptender", target, name: "example-coordinator", displayName, task: "Fictional task", dryRun: true }, undefined, run));
    assert.ok(seen.includes("--display-name"));
    assert.equal(seen[seen.indexOf("--display-name") + 1], displayName);
    assert.equal(ok.plan.displayName, displayName);

    // Older CLI that omits displayName in JSON is still accepted.
    reply = { ...base };
    const older = planned(await setupOnHost({ bin: "looptender", target, name: "example-coordinator", displayName, task: "Fictional task", dryRun: true }, undefined, run));
    assert.equal(older.plan.displayName, undefined);

    // Mismatched displayName in CLI JSON fails closed.
    reply = { ...base, displayName: "Wrong Name" };
    await failsClosed(setupOnHost({ bin: "looptender", target, name: "example-coordinator", displayName, task: "Fictional task", dryRun: true }, undefined, run));
  } finally { await rm(root, { recursive: true, force: true }); }
});
