import { test } from "node:test";
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { access, mkdir, mkdtemp, readFile, realpath, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { delimiter, join } from "node:path";
import { promisify } from "node:util";
import { createFakePluginHost, makeHostResponse, makeThreadResponse } from "@get-bb/plugin-sdk/testing";
import plugin from "./server.ts";
import { hostContract } from "./host-contract.ts";
import { threadRequestOnHost } from "./thread-request.ts";
import { MAX_NOTE_BYTES, REQUEST_CALLER, REQUEST_CHECK, REQUEST_NO_LOOP, REQUEST_NO_THREAD, REQUEST_SEVERAL, REQUEST_TOO_OLD, REQUEST_UNKNOWN, REQUEST_UNREADABLE, REQUEST_USAGE, parseRequestNote } from "./thread-request-contract.ts";
import { reasonLines, type StatusDetails } from "./status-details.ts";
import { writeStandIn } from "./stand-in.ts";

const NOTE = "Release notes are merged.";
const REQUESTED = "example-app: completion requested, not recorded yet. The loop's supervisor records it at its next check. The request expires at 2026-12-28T09:00:00Z.";
const agent = (bbThread: string) => ({ adapter: "bb", bbThread });
const statusOf = (loop: string, primary: string, target = primary, more: object = {}) => ({ loop, target: target === primary ? "primary" : "fallback-1", controlState: "enabled", control: {}, window: "open", state: {}, daemon: { state: "responsive" }, primaryAgent: agent(primary), targetAgent: agent(target), ...more });
type Result = { exitCode?: number; stdout?: string; stderr?: string };

async function world(loops: Record<string, object | null>, answer = `printf '%s\\n' "${REQUESTED}"`) {
  const dir = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-thread-request-")));
  const program = join(dir, "looptender-stand-in"), log = join(dir, "calls.log"), noteFile = join(dir, "note.txt");
  const cases: string[] = [], configs: string[] = [];
  for (const [name, status] of Object.entries(loops)) {
    const config = join(dir, name, "looptender.yaml");
    await mkdir(join(dir, name)); await writeFile(config, "fictional\n"); configs.push(config);
    if (status) { await writeFile(join(dir, `${name}.json`), JSON.stringify(status)); cases.push(`"${config}") cat "${join(dir, `${name}.json`)}"; exit 0;;`); }
  }
  await writeStandIn(program, `#!/bin/sh
for last; do :; done
case "$1" in
version|registry|client) exit 1;;
status) case "$last" in ${cases.join(" ")} esac; exit 1;;
esac
printf '%s thread=%s\\n' "$*" "$BB_THREAD_ID" >> "${log}"
cat > "${noteFile}"
. "${join(dir, "answer.sh")}"
`);
  const answerWith = (script: string) => writeFile(join(dir, "answer.sh"), `${script}\n`);
  await answerWith(answer);
  const { bb, harness } = createFakePluginHost({ pluginId: "keepgoing", settings: { keepgoingPath: program, configs: configs.join("\n") } });
  await plugin(bb);
  return {
    configs, harness, answerWith,
    ask: async (argv: string[], threadId?: string) => await harness.behavior.runCli(argv, threadId === undefined ? {} : { threadId }) as Result,
    calls: async () => (await readFile(log, "utf8").catch(() => "")).split("\n").filter(Boolean),
    note: async () => await readFile(noteFile, "utf8"),
    dispose: async () => { await harness.lifecycle.dispose(); await rm(dir, { recursive: true, force: true }); },
  };
}

test("each command leaves one request for the calling thread's loop, with the note on standard input only", async () => {
  for (const command of ["complete", "await-user"]) {
    const w = await world({ "example-app": statusOf("example-app", "thr_example1"), "other-app": statusOf("other-app", "thr_example2") });
    try {
      const r = await w.ask([command, "--note", NOTE], "thr_example1");
      assert.equal(r.exitCode, 0, JSON.stringify(r));
      assert.equal(r.stdout, `${REQUESTED}\n${REQUEST_CHECK} ${REQUEST_CALLER}\n`);
      assert.deepEqual(await w.calls(), [`${command} --request --via bb-plugin --note-stdin -c ${w.configs[0]} thread=thr_example1`]);
      assert.equal(await w.note(), NOTE);
      assert.ok(!(await w.calls()).join().includes(NOTE), "the note is never an argument");
    } finally { await w.dispose(); }
  }
});

test("nothing is asked without exactly one readable loop whose current route is the calling thread", async () => {
  const cases: [string, Record<string, object | null>, string | undefined, string][] = [
    ["no loop", { "example-app": statusOf("example-app", "thr_example2") }, "thr_example1", REQUEST_NO_LOOP],
    ["a lane of the loop's thread", { "example-app": statusOf("example-app", "thr_example1") }, "thr_lane1", REQUEST_NO_LOOP],
    ["an earlier thread after a handoff", { "example-app": statusOf("example-app", "thr_example1", "thr_example2") }, "thr_example1", REQUEST_NO_LOOP],
    ["two loops", { "example-app": statusOf("example-app", "thr_example1"), "other-app": statusOf("other-app", "thr_example1") }, "thr_example1", REQUEST_SEVERAL],
    ["an unreadable loop", { "example-app": statusOf("example-app", "thr_example1"), "other-app": null }, "thr_example1", REQUEST_UNREADABLE],
    ["no thread", { "example-app": statusOf("example-app", "thr_example1") }, undefined, REQUEST_NO_THREAD],
    ["not a thread ID", { "example-app": statusOf("example-app", "thr_example1") }, "example", REQUEST_NO_THREAD],
  ];
  for (const [name, loops, thread, text] of cases) {
    const w = await world(loops);
    try {
      const r = await w.ask(["complete"], thread);
      assert.equal(r.exitCode, 1, name); assert.equal(r.stderr, text, name); assert.match(text, /nothing was requested/);
      assert.deepEqual(await w.calls(), [], name);
    } finally { await w.dispose(); }
  }
});

test("the thread a handoff moved the loop to may ask", async () => {
  const w = await world({ "example-app": statusOf("example-app", "thr_example1", "thr_example2") });
  try {
    assert.equal((await w.ask(["await-user"], "thr_example2")).exitCode, 0);
    assert.match((await w.calls()).join(), /^await-user --request .* thread=thr_example2$/);
    assert.equal(await w.note(), "");
  } finally { await w.dispose(); }
});

test("a call that names another thread is taken as that thread, and the answer says BB does not confirm it", async () => {
  const w = await world({ "example-app": statusOf("example-app", "thr_example1") });
  try {
    const claimed = await w.ask(["complete"], "thr_example1");
    assert.equal(claimed.exitCode, 0); assert.match(String(claimed.stdout), /BB does not confirm which thread ran this command/);
  } finally { await w.dispose(); }
});

test("a loop name, another option or too long a note is refused before anything runs", async () => {
  const w = await world({ "example-app": statusOf("example-app", "thr_example1") });
  try {
    for (const args of [["example-app"], ["--thread", "thr_example2"], ["--note"], ["--note", "a", "b"]]) {
      const r = await w.ask(["complete", ...args], "thr_example1");
      assert.equal(r.exitCode, 2); assert.equal(r.stderr, REQUEST_USAGE);
    }
    const long = await w.ask(["complete", "--note", "é".repeat(MAX_NOTE_BYTES / 2 + 1)], "thr_example1");
    assert.equal(long.exitCode, 1); assert.match(String(long.stderr), /longer than 8192 bytes, so nothing was requested/);
    assert.deepEqual(await w.calls(), []);
  } finally { await w.dispose(); }
  assert.equal(parseRequestNote(["--note=a=b"]), "a=b"); assert.equal(parseRequestNote([]), "");
});

test("a refusal, an older program and an unknown outcome are told apart, and none is retried or sent to the direct command", async () => {
  const refusal = "complete refused, nothing requested: the loop is paused";
  const cases: [string, string, string][] = [
    ["refused", `echo '${refusal}' >&2; exit 1`, refusal],
    ["pending", "echo 'complete: an earlier completion request is still pending, so nothing new was requested.' >&2; exit 1", "complete: an earlier completion request is still pending, so nothing new was requested."],
    ["older program", "printf 'flag provided but not defined: -request\\nUsage of complete:\\n' >&2; exit 2", REQUEST_TOO_OLD],
    ["bad configuration", "echo 'config: open /private/example/looptender.yaml: no such file or directory' >&2; exit 2", "looptender could not read the loop's configuration, so nothing was requested."],
    ["another failure", "echo 'example failure' >&2; exit 1", REQUEST_UNKNOWN],
    ["a crash", "echo 'panic: example' >&2; exit 2", REQUEST_UNKNOWN],
    ["no answer", "exit 0", REQUEST_UNKNOWN],
    ["killed", "kill -9 $$", REQUEST_UNKNOWN],
  ];
  const w = await world({ "example-app": statusOf("example-app", "thr_example1") });
  try {
    for (const [index, [name, script, text]] of cases.entries()) {
      await w.answerWith(script);
      const r = await w.ask(["complete"], "thr_example1");
      assert.equal(r.exitCode, 1, name); assert.equal(r.stderr, text, name);
      const calls = await w.calls();
      assert.equal(calls.length, index + 1, name); assert.match(calls[index]!, /^complete --request --via bb-plugin /, name);
    }
  } finally { await w.dispose(); }
});

test("a timeout, a dropped call and a missing program", async () => {
  const input = { bin: "looptender", configPath: "/private/example/looptender.yaml", declaration: "complete" as const, via: "bb-plugin" as const, threadId: "thr_example1", note: NOTE };
  const failed = (over: object) => async () => ({ error: Object.assign(new Error("example"), over), stdout: "", stderr: "" });
  assert.deepEqual(await threadRequestOnHost(input, undefined, failed({ killed: true, code: null })), { outcome: "unknown", text: REQUEST_UNKNOWN });
  assert.deepEqual(await threadRequestOnHost(input, undefined, failed({ name: "AbortError", code: "ABORT_ERR" })), { outcome: "unknown", text: REQUEST_UNKNOWN });
  assert.equal((await threadRequestOnHost(input, undefined, failed({ code: "ENOENT" }))).outcome, "refused");
});

const pendingText = "completion was requested at 2026-12-27T09:00:00Z and is not recorded yet; the supervisor decides at its next check, and a hold, a control change or a changed goal refuses it; it expires at 2026-12-28T09:00:00Z; asked through the BB plugin as thread thr_example1, which BB does not confirm";
const pending = { state: "pending", requestedAt: "2026-12-27T09:00:00Z", expiresAt: "2026-12-28T09:00:00Z", via: "bb-plugin", thread: "thr_example1", text: pendingText };

test("a request shows on the status line and in the card's reasons, with the unconfirmed caller", async () => {
  const w = await world({ "example-app": statusOf("example-app", "thr_example1", "thr_example1", { completionRequest: pending, awaitRequest: { ...pending, text: "a hold for a person was requested" } }) });
  try {
    const line = String((await w.ask(["status"])).stdout).split("\n")[0]!;
    const asked = "(expires 2026-12-28T09:00:00Z; asked through the BB plugin as thread thr_example1, which BB does not confirm)";
    assert.ok(line.includes(`\tcompletion=requested, not recorded yet ${asked}\thold=requested, not set yet ${asked}`), line);
    const { loops } = await w.harness.behavior.callRpc("forThread", { threadId: "thr_example1" }) as { loops: { details: StatusDetails }[] };
    assert.deepEqual(reasonLines("enabled", null, loops[0]!.details), ["Request: a hold for a person was requested", `Completion request: ${pendingText}`]);
  } finally { await w.dispose(); }
});

test("a Codex request names no caller, an unusable one says so, a recorded one adds no tag, and an unknown shape is reported", async () => {
  const w = await world({
    codex: statusOf("codex", "thr_a", "thr_a", { completionRequest: { state: "pending", expiresAt: pending.expiresAt, text: "x" } }),
    broken: statusOf("broken", "thr_b", "thr_b", { awaitRequest: { state: "unreadable", text: "x" } }),
    applied: statusOf("applied", "thr_c", "thr_c", { completionRequest: { state: "applied", text: "x" } }),
    shape: statusOf("shape", "thr_d", "thr_d", { completionRequest: { text: 1 } }),
  });
  try {
    const lines = String((await w.ask(["status"])).stdout).split("\n");
    const line = (name: string) => lines.find(l => l.startsWith(`${name}\t`))!;
    assert.ok(line("codex").endsWith("\tcompletion=requested, not recorded yet (expires 2026-12-28T09:00:00Z)"), line("codex"));
    assert.ok(line("broken").endsWith("\thold=request unreadable (refused at the next check)"), line("broken"));
    assert.doesNotMatch(line("applied"), /completion=|hold=/);
    const { loops } = await w.harness.behavior.callRpc("forThread", { threadId: "thr_d" }) as { loops: { details: StatusDetails }[] };
    assert.deepEqual(loops[0]!.details.unparsed, ["completionRequest"]);
  } finally { await w.dispose(); }
});

const record = { id: "setup_1", threadId: "thr_example1", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/projects/example", provider: "claude-code", configPath: "/private/example/looptender.yaml", loop: "example-app" };

async function saved(status: object, answer: () => unknown) {
  const thread = makeThreadResponse({ id: "thr_example1", environmentId: "env_example", projectId: "proj_example", providerId: "claude-code" });
  const asked: { hostId: string; input: unknown }[] = [], other: string[] = [];
  const { bb, harness } = createFakePluginHost({
    pluginId: "keepgoing", settings: { keepgoingPath: "looptender", configs: "" },
    sdk: { threads: { get: async () => thread }, hosts: { get: async () => makeHostResponse({ id: "host_example", status: "connected" }) } },
    experimental_callHostRpc: async ({ method, input, hostId }) => {
      if (method === "threadRequest") { asked.push({ hostId, input: hostContract.threadRequest.input.parse(input) }); return answer(); }
      other.push(`${method}:${(input as { operation?: string }).operation ?? ""}`);
      return { code: 0, data: status };
    },
  });
  await plugin(bb);
  await bb.storage.kv.set("setups.v1", [record]);
  return { harness, asked, other };
}

test("a saved loop is asked on the device that holds it, also by the thread a handoff moved it to", async () => {
  const w = await saved(statusOf("example-app", "thr_example1", "thr_example2"), () => ({ outcome: "requested", text: REQUESTED }));
  try {
    const earlier = await w.harness.behavior.runCli(["complete"], { threadId: "thr_example1" });
    assert.equal(earlier.exitCode, 1); assert.deepEqual(w.asked, []);
    const now = await w.harness.behavior.runCli(["complete", "--note", NOTE], { threadId: "thr_example2" });
    assert.equal(now.exitCode, 0, JSON.stringify(now));
    assert.deepEqual(w.asked, [{ hostId: "host_example", input: { bin: "looptender", configPath: record.configPath, declaration: "complete", via: "bb-plugin", threadId: "thr_example2", note: NOTE } }]);
    assert.deepEqual([...new Set(w.other)], ["command:status"], "the plugin writes no control itself");
  } finally { await w.harness.lifecycle.dispose(); }
});

test("a call the device never answers has an unknown outcome and is not made again", async () => {
  const w = await saved(statusOf("example-app", "thr_example1"), () => { throw new Error("example disconnect"); });
  try {
    const r = await w.harness.behavior.runCli(["await-user"], { threadId: "thr_example1" });
    assert.equal(r.exitCode, 1); assert.equal(r.stderr, REQUEST_UNKNOWN); assert.equal(w.asked.length, 1);
  } finally { await w.harness.lifecycle.dispose(); }
});

test("a call BB already dropped asks nothing", async () => {
  const w = await saved(statusOf("example-app", "thr_example1"), () => ({ outcome: "requested", text: REQUESTED }));
  try {
    const r = await w.harness.behavior.runCli(["complete"], { threadId: "thr_example1", signal: AbortSignal.abort() });
    assert.equal(r.exitCode, 1); assert.match(String(r.stderr), /nothing was requested/); assert.deepEqual(w.asked, []);
  } finally { await w.harness.lifecycle.dispose(); }
});

test("built CLI takes the plugin's request, writes the note once and changes no control", { skip: process.platform === "win32" || !process.env.KEEPGOING_TEST_BINARY }, async () => {
  const bin = process.env.KEEPGOING_TEST_BINARY!, exec = promisify(execFile);
  const root = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-thread-request-cli-")));
  const before = { ...process.env };
  try {
    const project = join(root, "project"), bins = join(root, "bin"), home = join(root, "home"), loop = join(root, "loop"), trap = join(root, "unexpected-provider-call");
    await Promise.all([project, bins, home].map(d => mkdir(d)));
    await writeFile(join(bins, "bb"), `#!/bin/sh\nprintf called > '${trap}'\nexit 1\n`, { mode: 0o700 });
    Object.assign(process.env, { HOME: home, XDG_CONFIG_HOME: join(home, "config"), LOOPTENDER_REGISTRY_DIR: join(root, "registry"), PATH: bins + delimiter + before.PATH, GIT_AUTHOR_NAME: "Example", GIT_AUTHOR_EMAIL: "example@example.com", GIT_COMMITTER_NAME: "Example", GIT_COMMITTER_EMAIL: "example@example.com" });
    for (const name of ["BB_THREAD_ID", "LOOPTENDER_LANE_ID", "LOOPTENDER_SUPERVISED_LOOP", "KEEPGOING_SUPERVISED_LOOP"]) delete process.env[name];
    await exec("git", ["init", "-q", project]);
    await exec("git", ["-C", project, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + join(root, "no-hooks"), "commit", "--allow-empty", "-qm", "test: initialize fixture"]);
    await exec(bin, ["init", "--non-interactive", "--name", "example-app", "--agent", "bb", "--thread", "thr_example1", "--provider", "claude-code", "--project", project, "--directory", loop, "--task", "Fictional task."]);
    const config = join(loop, "looptender.yaml"), control = join(loop, "state", "control.json");
    await exec(bin, ["enable", "-c", config], { env: { ...process.env, BB_THREAD_ID: "thr_example1" } });
    const controls = await readFile(control, "utf8");
    const { bb, harness } = createFakePluginHost({ pluginId: "keepgoing", settings: { keepgoingPath: bin, configs: config } });
    await plugin(bb);
    try {
      const refused = await harness.behavior.runCli(["complete", "--note", NOTE], { threadId: "thr_example2" });
      assert.equal(refused.stderr, REQUEST_NO_LOOP);
      const r = await harness.behavior.runCli(["complete", "--note", NOTE], { threadId: "thr_example1" });
      assert.equal(r.exitCode, 0, JSON.stringify(r));
      assert.match(String(r.stdout), /completion requested, not recorded yet\..*No supervisor answered.*expires at /);
      const left = JSON.parse(await readFile(join(loop, "state", "native-lanes", "requests", "complete.request"), "utf8"));
      assert.equal(left.version, 2); assert.equal(left.via, "bb-plugin"); assert.equal(left.note, NOTE); assert.equal(left.binding.thread, "thr_example1");
      const again = await harness.behavior.runCli(["complete"], { threadId: "thr_example1" });
      assert.equal(again.exitCode, 1); assert.match(String(again.stderr), /still pending, so nothing new was requested/);
      assert.equal(await readFile(control, "utf8"), controls);
      const listed = String((await harness.behavior.runCli(["status"])).stdout);
      assert.match(listed, /^example-app\tenabled\t.*\tcompletion=requested, not recorded yet \(expires .*as thread thr_example1, which BB does not confirm\)/m);
      const wait = await harness.behavior.runCli(["await-user", "--note", NOTE], { threadId: "thr_example1" });
      assert.equal(wait.exitCode, 0, JSON.stringify(wait)); assert.match(String(wait.stdout), /hold requested, not set yet/);
      const held = join(loop, "state", "native-lanes", "requests", "await-user.request");
      await rm(held);
      const byTool = await harness.behavior.callAgentTool("looptender_ask_for_this_loop", { request: "await-user", note: NOTE }, { threadId: "thr_example1", projectId: "proj_example" }) as { content: { text: string }[]; isError?: boolean };
      assert.equal(byTool.isError, undefined, JSON.stringify(byTool)); assert.match(byTool.content[0]!.text, /hold requested, not set yet[^]*looptender did not check that, and its records say so/);
      const asked = JSON.parse(await readFile(held, "utf8"));
      assert.equal(asked.version, 2); assert.equal(asked.via, "bb-plugin-tool"); assert.equal(asked.note, NOTE); assert.equal(asked.binding.thread, "thr_example1");
      assert.match(String((await harness.behavior.runCli(["status"])).stdout), /\thold=requested, not set yet \(expires [^)]*as thread thr_example1, where BB supplies the thread; looptender did not check that\)/);
      assert.equal(await readFile(control, "utf8"), controls);
      await assert.rejects(access(trap));
    } finally { await harness.lifecycle.dispose(); }
  } finally {
    for (const name of Object.keys(process.env)) if (!(name in before)) delete process.env[name];
    Object.assign(process.env, before);
    await rm(root, { recursive: true, force: true });
  }
});
