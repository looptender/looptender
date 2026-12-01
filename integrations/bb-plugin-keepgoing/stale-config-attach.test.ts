import { test } from "node:test";
import assert from "node:assert/strict";
import { chmod, mkdtemp, realpath, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createFakePluginHost, makeHostResponse, makeThreadResponse } from "@get-bb/plugin-sdk/testing";
import plugin, { rpcContract } from "./server.ts";
import { hostContract } from "./host-contract.ts";
import { setupResult } from "./setup-contract.ts";

async function makeFakeLooptender(dir: string) {
  const bin = join(dir, "fake-looptender");
  const script = `#!/usr/bin/env node
const fs = require("node:fs");
const args = process.argv.slice(2);
const cmd = args[0];
if (cmd === "version") { process.stdout.write("v0.4.0\\n"); process.exit(0); }
if (cmd === "registry" && args[1] === "list") { process.stdout.write(JSON.stringify({ entries: [] })); process.exit(0); }
const ci = args.indexOf("-c");
const cfg = ci >= 0 ? args[ci + 1] : "";
if (!cfg || !fs.existsSync(cfg)) {
  process.stderr.write("config not found\\n");
  process.exit(1);
}
const raw = fs.readFileSync(cfg, "utf8").trim();
if (raw === "CORRUPT") {
  process.stderr.write("invalid yaml\\n");
  process.exit(1);
}
if (cmd === "status") {
  process.stdout.write(raw);
  process.exit(0);
}
if (cmd === "pause" || cmd === "stop") {
  process.stdout.write(cmd + " done\\n");
  process.exit(0);
}
process.exit(1);
`;
  await writeFile(bin, script, "utf8");
  await chmod(bin, 0o755);
  return bin;
}

const statusJson = (loop: string, threadId: string) => JSON.stringify({
  loop,
  target: "primary",
  controlState: "enabled",
  control: {},
  window: "open",
  state: {},
  primaryAgent: { adapter: "bb", provider: "codex", bbThread: threadId },
  targetAgent: { adapter: "bb", provider: "codex", bbThread: threadId },
  daemon: { state: "responsive" },
});

test("stale missing Loop configs path emits a non-blocking warning instead of poisoning healthy threads or CLI pause", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "looptender-stale-")));
  try {
    const bin = await makeFakeLooptender(root);
    const healthyPath = join(root, "healthy-loop.yaml");
    const missingPath = join(root, "deleted-thread", "looptender.yaml");
    await writeFile(healthyPath, statusJson("healthy-loop", "thr_healthy"), "utf8");

    const otherThread = makeThreadResponse({ id: "thr_fresh", environmentId: "env_example", projectId: "proj_example", providerId: "codex" });
    const host = makeHostResponse({ id: "host_example", status: "connected" });
    const environment = { id: "env_example", projectId: "proj_example", hostId: host.id, path: "/projects/example", isGitRepo: true, status: "ready", hostLifecycle: "active", lifecycle: { phase: "active" } };

    const { bb, harness } = createFakePluginHost({
      pluginId: "keepgoing",
      settings: { looptenderPath: bin, configs: `${missingPath}\n${healthyPath}` },
      sdk: {
        threads: { get: async ({ threadId }: { threadId: string }) => ({ ...otherThread, id: threadId }) },
        environments: { get: async () => environment },
        hosts: { get: async () => host },
      },
      experimental_callHostRpc: async ({ method, input }) => {
        if (method === "attachment") return {};
        if (method === "init") {
          const p = hostContract.init.input.parse(input);
          return { plan: { withGoal: true, loop: p.name, project: p.target.project, configPath: "/private/fresh-loop/looptender.yaml", stateDir: "/private/fresh-loop/state", threadId: p.target.threadId, provider: p.target.provider, limits: { interval: "5m", wakeEvery: "1h", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3 } } };
        }
        throw new Error(`unexpected method ${method}`);
      },
    });
    try {
      await plugin(bb);

      // Healthy thread still loads cleanly, with no errors and no raw private path in RPC output.
      const healthy = rpcContract.forThread.output.parse(await harness.behavior.callRpc("forThread", { threadId: "thr_healthy" }));
      assert.equal(healthy.errors.length, 0);
      assert.equal(healthy.loops.length, 1);
      assert.equal(healthy.loops[0]!.loop, "healthy-loop");
      assert.equal(healthy.warnings?.length, 1);
      assert.match(healthy.warnings![0]!, /1 path in the Loop configs setting no longer exists/);
      assert.ok(!JSON.stringify(healthy).includes(missingPath), "RPC output must never expose private paths");

      // Unsupervised thread can still run Add to Looptender preview.
      const preview = setupResult.parse(await harness.behavior.callRpc("setup", {
        action: "preview", threadId: "thr_fresh", name: "fresh-loop", task: "Fictional task", withGoal: true,
      }));
      assert.equal(preview.ok, true, preview.message);

      // CLI status succeeds with healthy loop on stdout and stale path remediation on stderr.
      const cliStatus = await harness.behavior.runCli(["status"]);
      assert.equal(cliStatus.exitCode, 0, JSON.stringify(cliStatus));
      assert.match(String(cliStatus.stdout), /healthy-loop/);
      assert.match(String(cliStatus.stderr), /skipping 1 missing Loop configs path/);
      assert.match(String(cliStatus.stderr), /bb plugin config keepgoing get configs/);

      // CLI pause succeeds for the uniquely matched healthy loop while surfacing the stale warning.
      const cliPause = await harness.behavior.runCli(["pause", "healthy-loop"]);
      assert.equal(cliPause.exitCode, 0, JSON.stringify(cliPause));
      assert.match(String(cliPause.stdout), /pause done/);
      assert.match(String(cliPause.stderr), /skipping 1 missing Loop configs path/);
    } finally {
      await harness.lifecycle.dispose();
    }
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test("existing unreadable Loop configs file stays unavailable and keeps CLI pause fail-closed", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "looptender-corrupt-")));
  try {
    const bin = await makeFakeLooptender(root);
    const healthyPath = join(root, "healthy-loop.yaml");
    const corruptPath = join(root, "corrupt-loop.yaml");
    await writeFile(healthyPath, statusJson("healthy-loop", "thr_healthy"), "utf8");
    await writeFile(corruptPath, "CORRUPT", "utf8");

    const { bb, harness } = createFakePluginHost({
      pluginId: "keepgoing",
      settings: { looptenderPath: bin, configs: `${corruptPath}\n${healthyPath}` },
    });
    try {
      await plugin(bb);
      const res = rpcContract.forThread.output.parse(await harness.behavior.callRpc("forThread", { threadId: "thr_healthy" }));
      assert.equal(res.errors.length, 1);
      assert.equal(res.warnings, undefined);
      assert.ok(!JSON.stringify(res).includes(corruptPath));

      const cliPause = await harness.behavior.runCli(["pause", "healthy-loop"]);
      assert.equal(cliPause.exitCode, 1);
      assert.match(String(cliPause.stderr), /incomplete/);
    } finally {
      await harness.lifecycle.dispose();
    }
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test("forThread discovers an attachable CLI-registered loop when no plugin loop matches and skips discovery when one already exists", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "looptender-discover-")));
  try {
    const bin = await makeFakeLooptender(root);
    const knownPath = join(root, "other-loop.yaml");
    await writeFile(knownPath, statusJson("other-loop", "thr_other"), "utf8");

    const thread = makeThreadResponse({ id: "thr_cli_loop", environmentId: "env_example", projectId: "proj_example", providerId: "codex" });
    const host = makeHostResponse({ id: "host_example", status: "connected" });
    const environment = { id: "env_example", projectId: "proj_example", hostId: host.id, path: "/projects/example", isGitRepo: true, status: "ready", hostLifecycle: "active", lifecycle: { phase: "active" } };
    const seenAttachInputs: unknown[] = [];

    const { bb, harness } = createFakePluginHost({
      pluginId: "keepgoing",
      settings: { looptenderPath: bin, configs: knownPath },
      sdk: {
        threads: { get: async ({ threadId }: { threadId: string }) => ({ ...thread, id: threadId }) },
        environments: { get: async () => environment },
        hosts: { get: async () => host },
      },
      experimental_callHostRpc: async ({ method, input }) => {
        assert.equal(method, "attachment");
        const parsed = hostContract.attachment.input.parse(input);
        seenAttachInputs.push(parsed);
        return {
          matched: {
            registryId: "loop_0123456789abcdef0123456789abcdef",
            loop: "cli-registered-loop",
            displayName: "CLI registered loop",
            controlState: "enabled",
          },
        };
      },
    });
    try {
      await plugin(bb);

      // Thread with no plugin loop discovers the CLI-registered loop bound to it.
      const discovered = rpcContract.forThread.output.parse(await harness.behavior.callRpc("forThread", { threadId: "thr_cli_loop" }));
      assert.equal(discovered.loops.length, 0);
      assert.equal(discovered.errors.length, 0);
      assert.deepEqual(discovered.attachable, {
        registryId: "loop_0123456789abcdef0123456789abcdef",
        loop: "cli-registered-loop",
        displayName: "CLI registered loop",
        controlState: "enabled",
      });
      assert.equal(seenAttachInputs.length, 1);
      const firstCall = seenAttachInputs[0] as { matchThread?: boolean; excludeConfigPaths?: string[] };
      assert.equal(firstCall.matchThread, true);
      assert.deepEqual(firstCall.excludeConfigPaths, [knownPath]);

      // Thread that already has a plugin loop skips attachable discovery.
      const existing = rpcContract.forThread.output.parse(await harness.behavior.callRpc("forThread", { threadId: "thr_other" }));
      assert.equal(existing.loops.length, 1);
      assert.equal(existing.attachable, undefined);
      assert.equal(seenAttachInputs.length, 1);
    } finally {
      await harness.lifecycle.dispose();
    }
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
