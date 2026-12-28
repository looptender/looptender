import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdir, mkdtemp, readFile, realpath, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createFakePluginHost, makeHostResponse, makePluginAgentConfigurationContext, makeThreadResponse } from "@get-bb/plugin-sdk/testing";
import plugin from "./server.ts";
import { hostContract } from "./host-contract.ts";
import { createLoopThreads } from "./loop-threads.ts";
import { requestListingTags, type StatusDetails } from "./status-details.ts";
import { MAX_NOTE_BYTES, REQUEST_CALLER, REQUEST_NO_LOOP, REQUEST_SEVERAL, REQUEST_TOO_OLD, REQUEST_UNKNOWN, REQUEST_UNREADABLE } from "./thread-request-contract.ts";
import { writeStandIn } from "./stand-in.ts";

const TOOL = "looptender_ask_for_this_loop";
const SUPPLIED = "BB supplied this thread to the plugin's tool. looptender did not check that, and its records say so.";
const NOTE = "Release notes are merged.";
const REQUESTED = "example-app: completion requested, not recorded yet. The loop's supervisor records it at its next check. The request expires at 2026-12-28T09:00:00Z.";
const agent = (bbThread: string) => ({ adapter: "bb", bbThread });
const statusOf = (loop: string, primary: string, target = primary) => ({ loop, target: target === primary ? "primary" : "fallback-1", controlState: "enabled", control: {}, window: "open", state: {}, daemon: { state: "responsive" }, primaryAgent: agent(primary), targetAgent: agent(target) });
const contextOf = (id: string) => makePluginAgentConfigurationContext({ thread: { id }, project: { id: "proj_example" }, environment: { id: "env_example" }, host: { id: "host_example" } });
type Answer = { content: { text: string }[]; isError?: boolean };
const textOf = (r: Answer) => r.content.map(c => c.text).join("");

async function world(loops: Record<string, object | null>) {
  const dir = await realpath(await mkdtemp(join(tmpdir(), "keepgoing-agent-request-")));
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
  await answerWith(`printf '%s\\n' "${REQUESTED}"`);
  const { bb, harness } = createFakePluginHost({ pluginId: "keepgoing", agentSkillIds: ["keepgoing"], settings: { keepgoingPath: program, configs: configs.join("\n") } });
  await plugin(bb);
  return {
    configs, harness, answerWith,
    ask: async (input: unknown, threadId: string) => await harness.behavior.callAgentTool(TOOL, input, { threadId, projectId: "proj_example" }) as Answer,
    offered: async (threadId: string) => (await harness.behavior.resolveAgentConfiguration(contextOf(threadId))).tools.map(t => t.name),
    calls: async () => (await readFile(log, "utf8").catch(() => "")).split("\n").filter(Boolean),
    note: async () => await readFile(noteFile, "utf8"),
    dispose: async () => { await harness.lifecycle.dispose(); await rm(dir, { recursive: true, force: true }); },
  };
}

const until = async (what: string, check: () => Promise<boolean>) => {
  for (let i = 0; i < 200; i++) { if (await check()) return; await new Promise(resolve => setTimeout(resolve, 25)); }
  assert.fail(`timed out waiting for ${what}`);
};

test("one tool leaves either request for the thread BB supplies, and says looptender did not check it", async () => {
  for (const request of ["complete", "await-user"]) {
    const w = await world({ "example-app": statusOf("example-app", "thr_example1"), "other-app": statusOf("other-app", "thr_example2") });
    try {
      const r = await w.ask({ request, note: NOTE }, "thr_example1");
      assert.equal(r.isError, undefined, textOf(r));
      assert.ok(textOf(r).startsWith(REQUESTED), textOf(r)); assert.ok(textOf(r).endsWith(SUPPLIED), textOf(r));
      assert.ok(!textOf(r).includes(REQUEST_CALLER));
      assert.deepEqual(await w.calls(), [`${request} --request --via bb-plugin-tool --note-stdin -c ${w.configs[0]} thread=thr_example1`]);
      assert.equal(await w.note(), NOTE);
    } finally { await w.dispose(); }
  }
});

test("a thread, a loop or another control named in the arguments is refused before anything runs", async () => {
  const w = await world({ "example-app": statusOf("example-app", "thr_example1"), "other-app": statusOf("other-app", "thr_example2") });
  try {
    for (const input of [{ request: "complete", threadId: "thr_example2" }, { request: "complete", thread: "thr_example2" }, { request: "complete", loop: "other-app" }, { request: "resume" }, { request: "pause" }, { request: "stop" }, {}]) {
      await assert.rejects(w.ask(input, "thr_example1"), JSON.stringify(input));
    }
    const long = await w.ask({ request: "complete", note: "é".repeat(MAX_NOTE_BYTES / 2 + 1) }, "thr_example1");
    assert.equal(long.isError, true); assert.match(textOf(long), /longer than 8192 bytes, so nothing was requested/);
    assert.deepEqual(await w.calls(), []);
  } finally { await w.dispose(); }
});

test("the tool asks nothing without exactly one readable loop whose current route is the supplied thread", async () => {
  const cases: [string, Record<string, object | null>, string, string][] = [
    ["no loop", { "example-app": statusOf("example-app", "thr_example2") }, "thr_example1", REQUEST_NO_LOOP],
    ["a lane", { "example-app": statusOf("example-app", "thr_example1") }, "thr_lane1", REQUEST_NO_LOOP],
    ["an earlier thread after a handoff", { "example-app": statusOf("example-app", "thr_example1", "thr_example2") }, "thr_example1", REQUEST_NO_LOOP],
    ["two loops", { "example-app": statusOf("example-app", "thr_example1"), "other-app": statusOf("other-app", "thr_example1") }, "thr_example1", REQUEST_SEVERAL],
    ["an unreadable loop", { "example-app": statusOf("example-app", "thr_example1"), "other-app": null }, "thr_example1", REQUEST_UNREADABLE],
  ];
  await Promise.all(cases.map(async ([name, loops, thread, text]) => {
    const w = await world(loops);
    try {
      const r = await w.ask({ request: "complete" }, thread);
      assert.equal(r.isError, true, name); assert.equal(textOf(r), text, name);
      assert.deepEqual(await w.calls(), [], name);
    } finally { await w.dispose(); }
  }));
});

test("a refusal, an older program and an unknown outcome reach the agent as errors, and nothing is tried again another way", async () => {
  const usage = "complete: a request takes no other option, and its note only on standard input; nothing requested. usage: looptender complete|await-user --request --via bb-plugin [--note-stdin] [-c looptender.yaml]";
  const cases: [string, string, string][] = [
    ["refused", "echo 'complete refused, nothing requested: the loop is paused' >&2; exit 1", "complete refused, nothing requested: the loop is paused"],
    ["a program without requests", "printf 'flag provided but not defined: -request\\nUsage of complete:\\n' >&2; exit 2", REQUEST_TOO_OLD],
    ["a program that knows only the command's requests", `echo '${usage}' >&2; exit 2`, usage],
    ["unknown", "exit 0", REQUEST_UNKNOWN],
  ];
  const w = await world({ "example-app": statusOf("example-app", "thr_example1") });
  try {
    for (const [index, [name, script, text]] of cases.entries()) {
      await w.answerWith(script);
      const r = await w.ask({ request: "complete" }, "thr_example1");
      assert.equal(r.isError, true, name); assert.equal(textOf(r), text, name);
      const calls = await w.calls();
      assert.equal(calls.length, index + 1, name); assert.match(calls[index]!, /^complete --request --via bb-plugin-tool /, name);
    }
  } finally { await w.dispose(); }
});

test("the tool is offered to the thread a loop runs in now, and to no other", async () => {
  const w = await world({ "example-app": statusOf("example-app", "thr_example1"), "moved-app": statusOf("moved-app", "thr_earlier", "thr_example2") });
  try {
    await until("the configured loops to be read", async () => (await w.offered("thr_example2")).includes(TOOL));
    assert.deepEqual(await w.offered("thr_example1"), [TOOL]);
    for (const thread of ["thr_earlier", "thr_lane1", "thr_unsupervised"]) assert.deepEqual(await w.offered(thread), [], thread);
    await w.harness.behavior.setSettings({ configs: w.configs[1]! });
    await until("the removed loop to be dropped", async () => !(await w.offered("thr_example1")).includes(TOOL));
    assert.deepEqual(await w.offered("thr_example2"), [TOOL]);
  } finally { await w.dispose(); }
});

test("a saved loop follows its thread through a transfer, a handoff and its removal", () => {
  const threads = createLoopThreads();
  threads.save([{ id: "setup_1", threadId: "thr_example1" }]);
  assert.ok(threads.has("thr_example1"));
  threads.seen("setup_1", "thr_example2");
  assert.ok(threads.has("thr_example2")); assert.ok(!threads.has("thr_example1"));
  threads.save([{ id: "setup_1", threadId: "thr_example3" }]);
  assert.ok(threads.has("thr_example3")); assert.ok(!threads.has("thr_example2"));
  threads.seen("setup_1", undefined);
  assert.ok(!threads.has("thr_example3"), "a loop that runs outside BB now");
  threads.save([]);
  assert.ok(!threads.has("thr_example3"));
});

const record = { id: "setup_1", threadId: "thr_example1", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/projects/example", provider: "claude-code", configPath: "/private/example/looptender.yaml", loop: "example-app" };

test("a saved loop is asked on the device that holds it, only by its current thread, with no control of the plugin's own", async () => {
  const asked: { hostId: string; input: unknown }[] = [], other: string[] = [];
  const { bb, harness } = createFakePluginHost({
    pluginId: "keepgoing", agentSkillIds: ["keepgoing"], settings: { keepgoingPath: "looptender", configs: "" },
    sdk: { threads: { get: async () => makeThreadResponse({ id: "thr_example1", environmentId: "env_example", projectId: "proj_example", providerId: "claude-code" }) }, hosts: { get: async () => makeHostResponse({ id: "host_example", status: "connected" }) } },
    experimental_callHostRpc: async ({ method, input, hostId }) => {
      if (method === "threadRequest") { asked.push({ hostId, input: hostContract.threadRequest.input.parse(input) }); return { outcome: "requested", text: REQUESTED }; }
      other.push(`${method}:${(input as { operation?: string }).operation ?? ""}`);
      return { code: 0, data: statusOf("example-app", "thr_example1", "thr_example2") };
    },
  });
  await bb.storage.kv.set("setups.v1", [record]);
  await plugin(bb);
  try {
    const ask = async (threadId: string, signal?: AbortSignal) => await harness.behavior.callAgentTool(TOOL, { request: "complete", note: NOTE }, { threadId, projectId: "proj_example", ...(signal ? { signal } : {}) }) as Answer;
    assert.equal(textOf(await ask("thr_example1")), REQUEST_NO_LOOP);
    const dropped = await ask("thr_example2", AbortSignal.abort());
    assert.equal(dropped.isError, true); assert.match(textOf(dropped), /nothing was requested/); assert.deepEqual(asked, []);
    assert.equal((await ask("thr_example2")).isError, undefined);
    assert.deepEqual(asked, [{ hostId: "host_example", input: { bin: "looptender", configPath: record.configPath, declaration: "complete", via: "bb-plugin-tool", threadId: "thr_example2", note: NOTE } }]);
    assert.deepEqual([...new Set(other)], ["command:status"]);
    const names = async (id: string) => (await harness.behavior.resolveAgentConfiguration(contextOf(id))).tools.map(t => t.name);
    assert.deepEqual(await names("thr_example2"), [TOOL]); assert.deepEqual(await names("thr_example1"), []);
  } finally { await harness.lifecycle.dispose(); }
});

test("the status line tells the tool's request from the command's, and says neither caller was checked", () => {
  const tag = (via: string, thread?: string) => requestListingTags({ completionRequest: { state: "pending", expiresAt: "2026-12-28T09:00:00Z", via, ...(thread ? { thread } : {}), text: "x" } } as unknown as StatusDetails);
  assert.equal(tag("bb-plugin-tool", "thr_example1"), "\tcompletion=requested, not recorded yet (expires 2026-12-28T09:00:00Z; asked, as the request says, through the BB plugin's tool as thread thr_example1, where BB supplies the thread; looptender did not check that)");
  assert.ok(tag("bb-plugin-tool").endsWith("; asked, as the request says, through the BB plugin's tool, where BB supplies the thread; looptender did not check that)"));
  assert.match(tag("bb-plugin", "thr_example1"), /which BB does not confirm\)$/);
});
