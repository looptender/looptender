import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, readFile, realpath, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createFakePluginHost, makeHostResponse, makeThreadResponse, makeTurnFailedEvent } from "@get-bb/plugin-sdk/testing";
import { hostContract } from "./host-contract.ts";
import { WAKE_HINT_EVENT_ID_PATTERN, wakeHintHostInput, wakeHintHostOutput } from "./wake-hint-contract.ts";
import { wakeHintArgs, wakeHintOnHost } from "./wake-hint-host.ts";
import { createWakeHintForwarder, makeWakeHintEventId } from "./wake-hint-forwarder.ts";
import plugin from "./server.ts";

const settle = () => new Promise<void>(resolve => setTimeout(resolve, 25));

test("wakeHintArgs builds strict payload-free argv without --check", () => {
  assert.deepEqual(
    wakeHintArgs("/fictional/loop/looptender.yaml", "bb:thread.idle:0123456789abcdef"),
    ["hint", "-c", "/fictional/loop/looptender.yaml", "--source", "bb_plugin", "--event-id", "bb:thread.idle:0123456789abcdef", "--json"],
  );
  assert.deepEqual(
    wakeHintArgs("/fictional/loop/looptender.yaml"),
    ["hint", "-c", "/fictional/loop/looptender.yaml", "--source", "bb_plugin", "--json"],
  );
  assert.ok(!wakeHintArgs("/fictional/loop/looptender.yaml", "bb:turn.failed:abcdef0123456789").includes("--check"));
});

test("wakeHintHostInput rejects invalid eventId prose", () => {
  assert.equal(wakeHintHostInput.safeParse({ bin: "looptender", configPath: "/fictional/looptender.yaml", eventId: "bb:turn.failed:0123456789abcdef" }).success, true);
  assert.equal(wakeHintHostInput.safeParse({ bin: "looptender", configPath: "/fictional/looptender.yaml", eventId: "secret error prose" }).success, false);
  assert.equal(wakeHintHostInput.safeParse({ bin: "looptender", configPath: "/fictional/looptender.yaml", eventId: "a".repeat(65) }).success, false);
});

test("wakeHintOnHost parses verdict, handles older CLI without hint, and never throws", async () => {
  const seenArgs: string[][] = [];
  const ok = await wakeHintOnHost(
    { bin: "looptender", configPath: "/fictional/looptender.yaml", eventId: "bb:thread.idle:0123456789abcdef" },
    undefined,
    async (_bin, args) => {
      seenArgs.push(args);
      return { error: null, stdout: JSON.stringify({ loop: "example", verdict: "run", source: "bb_plugin", pending: true }), stderr: "" };
    },
  );
  assert.deepEqual(ok, { ok: true, verdict: "run" });
  assert.deepEqual(seenArgs, [["hint", "-c", "/fictional/looptender.yaml", "--source", "bb_plugin", "--event-id", "bb:thread.idle:0123456789abcdef", "--json"]]);

  const older = await wakeHintOnHost(
    { bin: "looptender", configPath: "/fictional/looptender.yaml" },
    undefined,
    async () => ({ error: Object.assign(new Error("exit 2"), { code: 2 }), stdout: "", stderr: "unknown subcommand \"hint\"" }),
  );
  assert.deepEqual(older, { ok: false, unsupported: true });

  const failed = await wakeHintOnHost(
    { bin: "looptender", configPath: "/fictional/looptender.yaml" },
    undefined,
    async () => { throw new Error("spawn failed"); },
  );
  assert.deepEqual(failed, { ok: false });
});

test("makeWakeHintEventId is bounded, sanitized, and omits raw thread ID", () => {
  const id = makeWakeHintEventId("interaction.pending", "thr_secret_thread_id", "nonce-1");
  assert.match(id, WAKE_HINT_EVENT_ID_PATTERN);
  assert.ok(id.startsWith("bb:interaction.pending:"));
  assert.ok(!id.includes("thr_secret_thread_id"));
  assert.ok(!id.includes("nonce-1"));
});

test("createWakeHintForwarder coalesces concurrent bursts per configPath and swallows errors", async () => {
  let releaseFirst!: () => void;
  const firstPending = new Promise<void>(resolve => { releaseFirst = resolve; });
  const calls: Array<{ hostId: string; configPath: string; eventId: string }> = [];
  let n = 0;
  const forwarder = createWakeHintForwarder({
    resolveTargets: async threadId =>
      threadId === "thr_a" ? [{ kind: "host", hostId: "host_1", configPath: "/fictional/a/looptender.yaml" }] : [],
    sendHost: async (hostId, configPath, eventId) => {
      calls.push({ hostId, configPath, eventId });
      if (calls.length === 1) await firstPending;
      if (calls.length === 2) throw new Error("transient host failure");
    },
    sendLocal: async () => {},
    nonce: () => `n${++n}`,
  });

  const p1 = forwarder.notify("turn.failed", "thr_a");
  const p2 = forwarder.notify("thread.failed", "thr_a");
  const p3 = forwarder.notify("thread.idle", "thr_a");
  await settle();
  assert.equal(calls.length, 1);
  releaseFirst();
  await Promise.all([p1, p2, p3]);
  assert.equal(calls.length, 1);

  await forwarder.notify("interaction.pending", "thr_a");
  assert.equal(calls.length, 2);
  assert.notEqual(calls[0]!.eventId, calls[1]!.eventId);

  forwarder.dispose();
  await forwarder.notify("thread.idle", "thr_a");
  assert.equal(calls.length, 2);
});

test("plugin forwards all four lifecycle events for supervised threads, ignores unmatched threads, and drops all payload text", async () => {
  const secretTitle = "TOP_SECRET_THREAD_TITLE_123";
  const secretAssistant = "TOP_SECRET_ASSISTANT_PROSE_456";
  const secretError = "TOP_SECRET_ERROR_STACK_789";
  const secretPrompt = "TOP_SECRET_INTERACTION_PROMPT_000";
  const secretTool = "TOP_SECRET_TOOL_NAME_999";

  const thread = makeThreadResponse({
    id: "thr_supervised",
    title: secretTitle,
    environmentId: "env_example",
    projectId: "proj_example",
    providerId: "codex",
  });
  const unmatchedThread = makeThreadResponse({
    id: "thr_unmatched",
    title: secretTitle,
    environmentId: "env_example",
    projectId: "proj_example",
    providerId: "codex",
  });
  const host = makeHostResponse({ id: "host_example", status: "connected" });
  const environment = {
    id: "env_example",
    projectId: "proj_example",
    hostId: host.id,
    path: "/projects/example",
    isGitRepo: true,
    status: "ready",
    hostLifecycle: "active",
    lifecycle: { phase: "active" },
  };
  const agent = { adapter: "bb", provider: "codex", bbThread: thread.id };
  const state = {
    loop: "example-loop",
    target: "primary",
    controlState: "enabled",
    control: {},
    window: "open",
    state: {},
    primaryAgent: agent,
    targetAgent: agent,
    daemon: { state: "responsive" },
  };

  const hintCalls: Array<{ hostId: string; input: unknown }> = [];
  const { bb, harness } = createFakePluginHost({
    pluginId: "keepgoing",
    settings: { looptenderPath: "/fictional/bin/looptender", configs: "" },
    sdk: {
      threads: { get: async ({ threadId }) => (threadId === thread.id ? thread : unmatchedThread) },
      environments: { get: async () => environment },
      hosts: { get: async () => host },
    },
    experimental_callHostRpc: async ({ method, input, hostId }) => {
      if (method === "wakeHint") {
        const parsed = hostContract.wakeHint.input.parse(input);
        hintCalls.push({ hostId, input: parsed });
        return wakeHintHostOutput.parse({ ok: true, verdict: "run" });
      }
      if (method === "command") {
        return { code: 0, data: state };
      }
      return { recognition: { recognized: [], complete: true } };
    },
  });

  try {
    await bb.storage.kv.set("setups.v1", [{
      id: "setup_example",
      loop: "example-loop",
      configPath: "/fictional/example-loop/looptender.yaml",
      hostId: host.id,
      threadId: thread.id,
      environmentId: environment.id,
      projectId: thread.projectId,
      project: environment.path,
      provider: "codex",
    }]);
    await plugin(bb);

    await harness.behavior.emitThreadEvent("turn.failed", makeTurnFailedEvent({
      threadId: thread.id,
      requestId: `req_${secretError}`,
      errorInfo: { code: "provider_error", message: secretError, retryable: true } as never,
    }));
    await settle();

    await harness.behavior.emitThreadEvent("thread.failed", {
      thread,
      error: secretError,
    });
    await settle();

    await harness.behavior.emitThreadEvent("thread.idle", {
      thread,
      lastAssistantText: secretAssistant,
    });
    await settle();

    await harness.behavior.emitThreadEvent("interaction.pending", {
      thread,
      interaction: {
        id: "int_example",
        threadId: thread.id,
        kind: "permission",
        toolName: secretTool,
        prompt: secretPrompt,
      } as never,
    });
    await settle();

    assert.equal(hintCalls.length, 4);
    const eventPrefixes = hintCalls.map(c => (c.input as { eventId?: string }).eventId ?? "");
    assert.ok(eventPrefixes[0]!.startsWith("bb:turn.failed:"));
    assert.ok(eventPrefixes[1]!.startsWith("bb:thread.failed:"));
    assert.ok(eventPrefixes[2]!.startsWith("bb:thread.idle:"));
    assert.ok(eventPrefixes[3]!.startsWith("bb:interaction.pending:"));

    for (const call of hintCalls) {
      assert.equal(call.hostId, host.id);
      const parsed = hostContract.wakeHint.input.parse(call.input);
      assert.equal(parsed.bin, "/fictional/bin/looptender");
      assert.equal(parsed.configPath, "/fictional/example-loop/looptender.yaml");
      assert.match(parsed.eventId ?? "", WAKE_HINT_EVENT_ID_PATTERN);
    }

    const serialized = JSON.stringify(hintCalls);
    for (const secret of [secretTitle, secretAssistant, secretError, secretPrompt, secretTool]) {
      assert.ok(!serialized.includes(secret), `leaked secret: ${secret}`);
    }

    await harness.behavior.emitThreadEvent("thread.active", { thread });
    await harness.behavior.emitThreadEvent("thread.archived", { thread });
    await harness.behavior.emitThreadEvent("turn.failed", makeTurnFailedEvent({ threadId: unmatchedThread.id }));
    await harness.behavior.emitThreadEvent("thread.failed", { thread: unmatchedThread, error: secretError });
    await harness.behavior.emitThreadEvent("thread.idle", { thread: unmatchedThread, lastAssistantText: secretAssistant });
    await harness.behavior.emitThreadEvent("interaction.pending", {
      thread: unmatchedThread,
      interaction: { id: "int_unmatched", threadId: unmatchedThread.id, kind: "permission" } as never,
    });
    await settle();

    assert.equal(hintCalls.length, 4);
    assert.equal(harness.inspection.logEntries.length, 0);
  } finally {
    await harness.lifecycle.dispose();
  }
});

test("plugin fails quietly on host RPC failure and older CLI unsupported response without breaking controls", async () => {
  const thread = makeThreadResponse({ id: "thr_fail_quiet", environmentId: "env_example", projectId: "proj_example", providerId: "codex" });
  const host = makeHostResponse({ id: "host_example", status: "connected" });
  const agent = { adapter: "bb", provider: "codex", bbThread: thread.id };
  const state = { loop: "quiet-loop", target: "primary", controlState: "enabled", control: {}, window: "open", state: {}, primaryAgent: agent, targetAgent: agent, daemon: { state: "responsive" } };
  let attempt = 0;

  const { bb, harness } = createFakePluginHost({
    pluginId: "keepgoing",
    settings: { looptenderPath: "/fictional/bin/looptender", configs: "" },
    experimental_callHostRpc: async ({ method }) => {
      if (method === "wakeHint") {
        attempt++;
        if (attempt === 1) throw new Error("host offline");
        return { ok: false, unsupported: true as const };
      }
      if (method === "command") return { code: 0, data: state };
      return { recognition: { recognized: [], complete: true } };
    },
  });

  try {
    await bb.storage.kv.set("setups.v1", [{
      id: "setup_quiet",
      loop: "quiet-loop",
      configPath: "/fictional/quiet-loop/looptender.yaml",
      hostId: host.id,
      threadId: thread.id,
      environmentId: "env_example",
      projectId: thread.projectId,
      project: "/projects/example",
      provider: "codex",
    }]);
    await plugin(bb);

    await harness.behavior.emitThreadEvent("thread.idle", { thread, lastAssistantText: null });
    await settle();
    await harness.behavior.emitThreadEvent("thread.failed", { thread, error: "boom" });
    await settle();

    assert.equal(attempt, 2);
    assert.equal(harness.inspection.logEntries.length, 0);

    const views = await harness.behavior.callRpc("forThread", { threadId: thread.id }) as { loops: Array<{ loop: string }> };
    assert.equal(views.loops.length, 1);
    assert.equal(views.loops[0]!.loop, "quiet-loop");
  } finally {
    await harness.lifecycle.dispose();
  }
});

test("plugin forwards server-local configured loop hints via fake CLI executable with zero payload leak", async () => {
  const dir = await realpath(await mkdtemp(join(tmpdir(), "looptender-wake-hint-test-")));
  const logPath = join(dir, "invocations.log");
  const fakeCli = join(dir, "fake-looptender");
  const configPath = join(dir, "looptender.yaml");
  await writeFile(configPath, "loop:\n  name: local-loop\n", "utf8");
  const statusJson = JSON.stringify({
    loop: "local-loop",
    target: "primary",
    controlState: "enabled",
    control: {},
    window: "open",
    state: {},
    primaryAgent: { adapter: "bb", provider: "codex", bbThread: "thr_local_supervised" },
    targetAgent: { adapter: "bb", provider: "codex", bbThread: "thr_local_supervised" },
  });
  const hintJson = JSON.stringify({ loop: "local-loop", verdict: "run", source: "bb_plugin", pending: true, recorded: true });
  const script = [
    "#!/bin/sh",
    `printf '%s\\n' "$*" >> "${logPath}"`,
    'case "$1" in',
    `  status) printf '%s\\n' '${statusJson}'; exit 0 ;;`,
    `  hint) printf '%s\\n' '${hintJson}'; exit 0 ;;`,
    "  *) exit 2 ;;",
    "esac",
    "",
  ].join("\n");
  await writeFile(fakeCli, script, { mode: 0o700 });

  const secretText = "LOCAL_SECRET_PAYLOAD_SHOULD_NOT_APPEAR";
  const matchedThread = makeThreadResponse({ id: "thr_local_supervised", title: secretText, environmentId: "env_local", projectId: "proj_local", providerId: "codex" });
  const otherThread = makeThreadResponse({ id: "thr_local_other", title: secretText, environmentId: "env_local", projectId: "proj_local", providerId: "codex" });

  const { bb, harness } = createFakePluginHost({
    pluginId: "keepgoing",
    settings: { looptenderPath: fakeCli, configs: configPath },
  });

  try {
    await plugin(bb);
    await harness.behavior.emitThreadEvent("thread.idle", { thread: matchedThread, lastAssistantText: secretText });
    let content = "";
    for (let i = 0; i < 100; i++) {
      content = await readFile(logPath, "utf8").catch(() => "");
      if (content.includes("hint ")) break;
      await new Promise<void>(resolve => setTimeout(resolve, 50));
    }
    await harness.behavior.emitThreadEvent("thread.idle", { thread: otherThread, lastAssistantText: secretText });
    await new Promise<void>(resolve => setTimeout(resolve, 150));

    const lines = (await readFile(logPath, "utf8")).trim().split("\n");
    const hintLines = lines.filter(l => l.startsWith("hint "));
    assert.equal(hintLines.length, 1);
    const argv = hintLines[0]!.split(" ");
    assert.equal(argv[0], "hint");
    assert.equal(argv[1], "-c");
    assert.equal(argv[2], configPath);
    assert.equal(argv[3], "--source");
    assert.equal(argv[4], "bb_plugin");
    assert.equal(argv[5], "--event-id");
    assert.match(argv[6]!, WAKE_HINT_EVENT_ID_PATTERN);
    assert.equal(argv[7], "--json");
    assert.equal(argv.length, 8);
    assert.ok(!argv.includes("--check"));
    assert.ok(!lines.join("\n").includes(secretText));
  } finally {
    await harness.lifecycle.dispose();
    await rm(dir, { recursive: true, force: true });
  }
});
