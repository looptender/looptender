import test from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, realpathSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createFakePluginHost, makeThreadResponse, makeHostResponse } from "@get-bb/plugin-sdk/testing";
import plugin from "./server.ts";
import { setupResult, type SetupTarget } from "./setup-contract.ts";
import { setupOnHost, type Execute } from "./setup-host.ts";
import { hostContract } from "./host-contract.ts";

const target: SetupTarget = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: "/fiction/private-workspace", provider: "codex" };
const input = { action: "preview", threadId: target.threadId, name: "example-loop", mode: "own", task: "Fictional task", takeover: "off" };
async function preview(options: { git: unknown; invalid?: "thread" | "environment" | "host" | "provider" | "lifecycle"; run?: Execute }) {
  const directory = mkdtempSync(join(realpathSync(tmpdir()), "setup-project-example-"));
  const thread = makeThreadResponse({ id: target.threadId, environmentId: target.environmentId, projectId: target.projectId, providerId: target.provider });
  const environment = { id: target.environmentId, projectId: target.projectId, hostId: target.hostId, path: directory, isGitRepo: options.git, status: "ready", hostLifecycle: "active", lifecycle: { phase: "active" } };
  const host = makeHostResponse({ id: target.hostId, status: "connected" });
  if (options.invalid === "thread") thread.id = "thr_wrong";
  if (options.invalid === "environment") environment.projectId = "proj_wrong";
  if (options.invalid === "host") host.id = "host_wrong";
  if (options.invalid === "provider") thread.providerId = "";
  if (options.invalid === "lifecycle") environment.lifecycle.phase = "removing";
  const calls: string[] = [];
  const f = createFakePluginHost({
    pluginId: "keepgoing", settings: { keepgoingPath: "fictional-program", configs: "" },
    sdk: { threads: { get: async () => thread }, environments: { get: async () => environment as never }, hosts: { get: async () => host } },
    experimental_callHostRpc: async ({ method, input: raw, hostId }) => {
      if (method === "attachment" && ((raw) as { matchThread?: boolean }).matchThread) return { recognition: { recognized: [], complete: true } };
      calls.push(method); assert.equal(hostId, target.hostId); assert.equal(method, "init");
      const request = hostContract.init.input.parse(raw);
      assert.equal(request.dryRun, true); assert.equal(request.target.threadId, target.threadId);
      assert.ok(options.run, "unexpected host dispatch");
      return setupOnHost(request, undefined, options.run);
    },
  });
  try {
    await plugin(f.bb);
    const result = setupResult.parse(await f.harness.behavior.callRpc("setup", input));
    assert.equal(result.ok, false); assert.equal(result.ticket, undefined); assert.equal(result.record, undefined);
    assert.equal(await f.bb.storage.kv.get("setups.v1"), undefined);
    assert.ok(!result.message.includes(directory)); assert.ok(!result.message.includes(target.project)); assert.ok(!result.message.includes(target.threadId));
    return { result, calls };
  } finally { await f.harness.lifecycle.dispose(); rmSync(directory, { recursive: true, force: true }); }
}

test("confirmed non-Git SDK workspace gets actionable refusal through actual setup RPC without host init", async () => {
  const { result, calls } = await preview({ git: false });
  assert.match(result.message, /form uses the thread's workspace/);
  assert.match(result.message, /BB reports is not a Git repository/);
  assert.match(result.message, /initial commit/);
  assert.match(result.message, /does not determine whether a commit is missing/);
  assert.match(result.message, /No setup command was run/);
  assert.deepEqual(calls, []);
});

test("missing or malformed Git metadata is unknown, not a confirmed non-Git diagnosis", async () => {
  for (const git of [undefined, null, "false", 0]) {
    const { result, calls } = await preview({ git });
    assert.match(result.message, /failed unexpectedly/); assert.ok(!result.message.includes("BB reports")); assert.deepEqual(calls, []);
  }
});

test("invalid target identity and lifecycle precede even explicit non-Git diagnosis", async () => {
  for (const invalid of ["thread", "environment", "host", "provider", "lifecycle"] as const) {
    const { result, calls } = await preview({ git: false, invalid });
    assert.match(result.message, /failed unexpectedly/); assert.ok(!result.message.includes("BB reports")); assert.deepEqual(calls, []);
  }
});

test("legacy CLI missing-initial-commit refusal still travels as bounded exit diagnostics, not SDK inference", async () => {
  let commands = 0;
  const { result, calls } = await preview({ git: true, run: async (_bin, args, _task, caller) => {
    commands++; assert.ok(args.includes("--dry-run")); assert.equal(caller, target.threadId);
    return { code: 2, data: null, emptyStdout: true, stderr: "init: project needs readable Git worktree metadata and an initial commit: HEAD is unavailable" };
  } });
  assert.match(result.message, /exited with status 2/); assert.match(result.message, /initial commit/);
  assert.match(result.message, /Nothing was created/); assert.ok(!result.message.includes("BB reports"));
  assert.deepEqual(calls, ["init"]); assert.equal(commands, 2);
});

test("partial-write and unknown command failures retain existing truthful refusal", async () => {
  for (const stderr of ["init: setup files may already exist", "init: an unclassified failure"]) {
    const { result } = await preview({ git: true, run: async () => ({ code: 1, data: null, emptyStdout: false, stderr }) });
    assert.match(result.message, /exited with status 1/); assert.ok(!result.message.includes("BB reports"));
    assert.match(result.message, /Nothing was created/);
  }
});
