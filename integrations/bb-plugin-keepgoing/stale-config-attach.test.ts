import { test } from "node:test";
import assert from "node:assert/strict";
import { chmod, mkdir, mkdtemp, realpath, rm, symlink, writeFile } from "node:fs/promises";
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

      // CLI status succeeds with healthy loop on stdout and stale path count remediation on stderr (never leaking paths).
      const cliStatus = await harness.behavior.runCli(["status"]);
      assert.equal(cliStatus.exitCode, 0, JSON.stringify(cliStatus));
      assert.match(String(cliStatus.stdout), /healthy-loop/);
      assert.match(String(cliStatus.stderr), /skipping 1 missing Loop configs path/);
      assert.match(String(cliStatus.stderr), /bb plugin config keepgoing get configs/);
      assert.ok(!JSON.stringify(cliStatus).includes(missingPath), "CLI status must never expose private missing paths");
      assert.ok(!String(cliStatus.stderr).includes("deleted-thread"), "CLI status stderr must never expose private path segments");

      // CLI pause succeeds for the uniquely matched healthy loop while surfacing the stale warning (without leaking paths).
      const cliPause = await harness.behavior.runCli(["pause", "healthy-loop"]);
      assert.equal(cliPause.exitCode, 0, JSON.stringify(cliPause));
      assert.match(String(cliPause.stdout), /pause done/);
      assert.match(String(cliPause.stderr), /skipping 1 missing Loop configs path/);
      assert.ok(!JSON.stringify(cliPause).includes(missingPath), "CLI pause must never expose private missing paths");
      assert.ok(!String(cliPause.stderr).includes("deleted-thread"), "CLI pause stderr must never expose private path segments");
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

test("discoverAttachable runs via non-blocking RPC without delaying forThread, respects host/stale exclusions, and skips child lanes and pending moves", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "looptender-discover-")));
  try {
    const bin = await makeFakeLooptender(root);
    const knownPath = join(root, "other-loop.yaml");
    const stalePath = join(root, "gone", "stale-loop.yaml");
    const sameHostSavedPath = join(root, "same-host-saved.yaml");
    const otherHostSavedPath = join(root, "other-host-saved.yaml");
    await writeFile(knownPath, statusJson("other-loop", "thr_other"), "utf8");

    const baseThread = makeThreadResponse({ id: "thr_cli_loop", environmentId: "env_example", projectId: "proj_example", providerId: "codex" });
    const host = makeHostResponse({ id: "host_example", status: "connected" });
    const environment = { id: "env_example", projectId: "proj_example", hostId: host.id, path: "/projects/example", isGitRepo: true, status: "ready", hostLifecycle: "active", lifecycle: { phase: "active" } };
    const seenAttachInputs: unknown[] = [];

    const { bb, harness } = createFakePluginHost({
      pluginId: "keepgoing",
      settings: { looptenderPath: bin, configs: `${knownPath}\n${stalePath}` },
      sdk: {
        threads: {
          get: async ({ threadId }: { threadId: string }) => ({
            ...baseThread,
            id: threadId,
            parentThreadId: threadId === "thr_child_lane" ? "thr_parent" : null,
          }),
        },
        environments: { get: async () => environment },
        hosts: { get: async () => host },
      },
      experimental_callHostRpc: async ({ method, input }) => {
        if (method === "command") {
          return { code: 0, data: JSON.parse(statusJson("saved-loop", "thr_saved_other")) };
        }
        assert.equal(method, "attachment");
        const parsed = hostContract.attachment.input.parse(input);
        if (parsed.registryId) {
          return {
            snapshot: {
              entry: { id: parsed.registryId, loop: "saved-loop", configPath: sameHostSavedPath, stateDir: join(root, "saved-state") },
              digest: "0".repeat(64),
              generation: 1,
              state: { controlState: "enabled", daemonState: "responsive", failedChecks: 0, lastCheck: null },
            },
          };
        }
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
      const targetFields = { environmentId: "env_example", projectId: "proj_example", hostId: host.id, project: "/projects/example", provider: "codex" };
      await bb.storage.kv.set("setups.v1", [
        { ...targetFields, id: "rec_same", threadId: "thr_saved_same", configPath: sameHostSavedPath, loop: "saved-same" },
        { ...targetFields, hostId: "host_other", id: "rec_other", threadId: "thr_saved_other", configPath: otherHostSavedPath, loop: "saved-other" },
      ]);
      await bb.storage.kv.set("moves.v1", [
        {
          id: "move_1", bin, createdAt: "2030-01-01T00:00:00Z",
          record: { ...targetFields, id: "rec_moving", threadId: "thr_moving_src", configPath: join(root, "moving.yaml"), loop: "moving-loop" },
          destination: { ...targetFields, threadId: "thr_moving_dst" },
        },
      ]);

      // forThread never calls attachment discovery and remains fast regardless of registry scan cost.
      const forThreadRes = rpcContract.forThread.output.parse(await harness.behavior.callRpc("forThread", { threadId: "thr_cli_loop" }));
      assert.equal(forThreadRes.loops.length, 0);
      assert.equal(forThreadRes.errors.length, 0);
      assert.equal(forThreadRes.attachable, undefined);
      assert.equal(seenAttachInputs.length, 0);

      // discoverAttachable discovers the loop, preserves stale configured paths and same-host saved paths, excludes other-host saved paths.
      const discovered = rpcContract.discoverAttachable.output.parse(await harness.behavior.callRpc("discoverAttachable", { threadId: "thr_cli_loop" }));
      assert.deepEqual(discovered.attachable, {
        registryId: "loop_0123456789abcdef0123456789abcdef",
        loop: "cli-registered-loop",
        displayName: "CLI registered loop",
        controlState: "enabled",
      });
      assert.equal(seenAttachInputs.length, 1);
      const firstCall = seenAttachInputs[0] as { matchThread?: boolean; excludeConfigPaths?: string[] };
      assert.equal(firstCall.matchThread, true);
      assert.deepEqual(firstCall.excludeConfigPaths, [knownPath, stalePath, sameHostSavedPath]);

      // Cached short-TTL call reuses result without spawning another host scan.
      const cached = rpcContract.discoverAttachable.output.parse(await harness.behavior.callRpc("discoverAttachable", { threadId: "thr_cli_loop" }));
      assert.deepEqual(cached, discovered);
      assert.equal(seenAttachInputs.length, 1);

      // Child lanes and threads with pending move intents skip discovery completely.
      const child = rpcContract.discoverAttachable.output.parse(await harness.behavior.callRpc("discoverAttachable", { threadId: "thr_child_lane" }));
      assert.equal(child.attachable, undefined);
      const movingDst = rpcContract.discoverAttachable.output.parse(await harness.behavior.callRpc("discoverAttachable", { threadId: "thr_moving_dst" }));
      assert.equal(movingDst.attachable, undefined);
      assert.equal(seenAttachInputs.length, 1);
    } finally {
      await harness.lifecycle.dispose();
    }
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test("broken symlink, EACCES parent dir, and missing binary + missing config all stay strictly fail-closed", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "looptender-failclosed-")));
  try {
    const bin = await makeFakeLooptender(root);
    const healthyPath = join(root, "healthy-loop.yaml");
    await writeFile(healthyPath, statusJson("healthy-loop", "thr_healthy"), "utf8");

    // (a) Broken symlink in Loop configs -> lstat succeeds on symlink -> fail closed.
    const brokenLink = join(root, "broken-link.yaml");
    await symlink(join(root, "does-not-exist.yaml"), brokenLink);
    {
      const { bb, harness } = createFakePluginHost({ pluginId: "keepgoing", settings: { looptenderPath: bin, configs: `${brokenLink}\n${healthyPath}` } });
      try {
        await plugin(bb);
        const res = rpcContract.forThread.output.parse(await harness.behavior.callRpc("forThread", { threadId: "thr_healthy" }));
        assert.equal(res.errors.length, 1);
        assert.equal(res.warnings, undefined);
        const cliPause = await harness.behavior.runCli(["pause", "healthy-loop"]);
        assert.equal(cliPause.exitCode, 1);
      } finally {
        await harness.lifecycle.dispose();
      }
    }

    // (b) EACCES unreadable parent directory -> lstat fails with EACCES -> fail closed.
    if (process.getuid?.() !== 0) {
      const restrictedDir = join(root, "no-access");
      const hiddenPath = join(restrictedDir, "looptender.yaml");
      await mkdir(restrictedDir, { mode: 0o700 });
      await writeFile(hiddenPath, statusJson("hidden", "thr_hidden"), "utf8");
      await chmod(restrictedDir, 0o000);
      try {
        const { bb, harness } = createFakePluginHost({ pluginId: "keepgoing", settings: { looptenderPath: bin, configs: `${hiddenPath}\n${healthyPath}` } });
        try {
          await plugin(bb);
          const res = rpcContract.forThread.output.parse(await harness.behavior.callRpc("forThread", { threadId: "thr_healthy" }));
          assert.equal(res.errors.length, 1);
          assert.equal(res.warnings, undefined);
          const cliPause = await harness.behavior.runCli(["pause", "healthy-loop"]);
          assert.equal(cliPause.exitCode, 1);
        } finally {
          await harness.lifecycle.dispose();
        }
      } finally {
        await chmod(restrictedDir, 0o700);
      }
    }

    // (c) Missing binary + missing config path -> spawnFailed -> fail closed.
    {
      const missingBin = join(root, "no-such-looptender");
      const missingCfg = join(root, "missing-dir", "looptender.yaml");
      const { bb, harness } = createFakePluginHost({ pluginId: "keepgoing", settings: { looptenderPath: missingBin, configs: missingCfg } });
      try {
        await plugin(bb);
        const res = rpcContract.forThread.output.parse(await harness.behavior.callRpc("forThread", { threadId: "thr_healthy" }));
        assert.equal(res.errors.length, 1);
        assert.equal(res.warnings, undefined);
      } finally {
        await harness.lifecycle.dispose();
      }
    }
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
