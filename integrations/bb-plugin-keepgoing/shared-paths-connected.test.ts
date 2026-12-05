import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdtempSync, realpathSync, mkdirSync, writeFileSync, readFileSync, readdirSync, lstatSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, isAbsolute } from "node:path";
import { createFakePluginHost, makeThreadResponse, makeHostResponse } from "@get-bb/plugin-sdk/testing";
import plugin from "./server.ts";
import { sharedPathsOnHost, runSharedPathsProcess } from "./shared-paths-host.ts";
import type { SharedPathsMode } from "./shared-paths-contract.ts";

// Opt-in native fixture. No installed host, RPC, project, settings or provider is used.
// Existing plugin CI runs on Linux: this Darwin/pinned-Git case honestly skips there.
test("registered shared paths CLI connects fictional SDK to built command and guardian", {
  skip: process.platform !== "darwin" || !process.env.KEEPGOING_TEST_BINARY,
  timeout: 90_000,
}, async t => {
  const supplied = process.env.KEEPGOING_TEST_BINARY!;
  assert.ok(isAbsolute(supplied));
  const binary = realpathSync(supplied);
  const root = mkdtempSync(join(realpathSync(tmpdir()), "fc3-connected-example-"));
  const repo = join(root, "repo"), linked = join(root, "linked"), state = join(root, "state");
  const config = join(root, "loop.yaml");
  const env = { PATH: "/usr/bin:/bin", LC_ALL: "C", TZ: "UTC", GIT_CONFIG_NOSYSTEM: "1", GIT_CONFIG_SYSTEM: "/dev/null", GIT_CONFIG_GLOBAL: "/dev/null", GIT_ATTR_NOSYSTEM: "1", GIT_TERMINAL_PROMPT: "0", GIT_NO_REPLACE_OBJECTS: "1", GIT_NO_LAZY_FETCH: "1" };
  function git(...args: string[]) {
    const r = spawnSync("/usr/bin/git", ["-c", "core.hooksPath=/dev/null", "-c", "protocol.allow=never", "-c", "user.name=Fictional User", "-c", "user.email=fixture@example.com", ...args], { cwd: repo, env, timeout: 10_000, maxBuffer: 65536, encoding: "utf8" });
    assert.ifError(r.error); assert.equal(r.status, 0, r.stderr); return r.stdout.trim();
  }
  function inventory(dir = root): unknown {
    return readdirSync(dir).sort().map(name => {
      const path = join(dir, name), s = lstatSync(path, { bigint: true });
      assert.ok(s.isDirectory() || s.isFile());
      return [name, s.mode.toString(), s.size.toString(), s.mtimeNs.toString(), s.isDirectory() ? inventory(path) : createHash("sha256").update(readFileSync(path)).digest("hex")];
    });
  }
  let dispose: (() => Promise<void>) | undefined;
  try {
    mkdirSync(repo); mkdirSync(state, { mode: 0o700 });
    git("init", "-q", "--initial-branch=main");
    writeFileSync(join(repo, "alpha"), "base\n"); git("add", "alpha"); git("commit", "-qm", "fictional base");
    const base = git("rev-parse", "HEAD");
    git("worktree", "add", "-q", "-b", "fiction-child", linked);
    writeFileSync(join(repo, "alpha"), "primary change\n"); writeFileSync(join(linked, "alpha"), "child change\n");
    writeFileSync(config, `version: 1\nloop:\n  name: example\n  state_dir: ${state}\n  adapter: bb\n  provider: example\n  bb: {thread: thr_parent}\n  prompt: Fictional task.\n  progress:\n    repositories: [${repo}]\n`, { mode: 0o600 });
    writeFileSync(join(state, "control.json"), JSON.stringify({ ownership: { threadId: "thr_parent", generation: 1 }, enabled: false, paused: true, stop: true, awaitingUser: true }), { mode: 0o600 });
    const record = { id: "record-example", threadId: "thr_parent", environmentId: "env_primary", projectId: "project_example", hostId: "host_example", project: repo, provider: "example", configPath: config, loop: "example" };
    const primary = makeThreadResponse({ id: record.threadId, parentThreadId: null, environmentId: record.environmentId, projectId: record.projectId, status: "idle", archivedAt: null, deletedAt: null });
    const child = makeThreadResponse({ id: "thr_child", parentThreadId: primary.id, environmentId: "env_child", projectId: record.projectId, status: "idle", archivedAt: null, deletedAt: null });
    let changed = false, changeAtClose = false, sameWorktree = false;
    const modes: SharedPathsMode[] = [], invocations: { bin: string; args: readonly string[] }[] = [];
    const host = createFakePluginHost({
      pluginId: "keepgoing", settings: { keepgoingPath: binary, configs: "" },
      sdk: {
        threads: {
          get: async ({ threadId }) => threadId === primary.id ? primary : child,
          list: async ({ archived, offset } = {}) => !archived && offset === 0 && !changed ? [child] : [],
        },
        environments: { get: async ({ environmentId }) => ({ id: environmentId, projectId: record.projectId, hostId: record.hostId, path: environmentId === primary.environmentId || sameWorktree ? repo : linked, status: "ready", lifecycle: { phase: "active" }, hostLifecycle: "active", isGitRepo: true }) },
        hosts: { get: async () => makeHostResponse({ id: record.hostId, status: "connected" }) },
      },
      experimental_callHostRpc: async ({ method, input, hostId, signal }) => {
        assert.equal(hostId, record.hostId);
        const mode = ({ sharedPathsDescribe: "describe", sharedPathsValidate: "validate", sharedPathsCollect: "collect" } as Record<string, SharedPathsMode>)[method];
        assert.ok(mode, `unexpected method ${method}`); modes.push(mode);
        const result = await sharedPathsOnHost(mode, input, signal ?? new AbortController().signal, async (bin, args, ...rest) => {
          assert.equal(bin, binary); assert.deepEqual(args, ["__shared-paths", mode, "--request-stdin", "--json"]);
          invocations.push({ bin, args }); return runSharedPathsProcess(bin, args, ...rest);
        });
        if (mode === "collect" && changeAtClose) changed = true;
        return result;
      },
    });
    dispose = () => host.harness.lifecycle.dispose();
    await plugin(host.bb); await host.bb.storage.kv.set("setups.v1", [record]);
    const before = inventory();
    const invoke = (...args: string[]) => host.harness.behavior.runCli(["shared-paths", "--record", record.id, "--host", record.hostId, "--json", ...args]);
    const d = await invoke("--describe"); assert.equal(d.exitCode, 0, d.stdout);
    assert.deepEqual(modes, ["describe"]); assert.equal(invocations.length, 1);
    const described = JSON.parse(d.stdout!);
    assert.deepEqual(described.selection, [1]);
    const args = ["--describe-token", described.token, "--sources", described.sources, "--base", `1:${base}`];
    function reset() { modes.length = 0; invocations.length = 0; changed = false; changeAtClose = false; sameWorktree = false; }
    await t.test("linked overlap and private map share actual frozen membership", async () => {
      reset(); const r = await invoke(...args, "--identifiers"); assert.equal(r.exitCode, 0, r.stdout);
      const data = JSON.parse(r.stdout!); assert.deepEqual(data.pairs, [{ a: "L1", b: "L2", count: 1, relationship: "independent" }]);
      assert.deepEqual(data.identifiers, [{ label: "L1", threadId: primary.id, role: "primary" }, { label: "L2", threadId: child.id, role: "child" }]);
      assert.deepEqual(modes, ["validate", "collect", "validate"]); assert.equal(invocations.length, 3); assert.deepEqual(inventory(), before);
    });
    await t.test("anonymous same-worktree output omits supplied identifiers and bindings", async () => {
      reset(); sameWorktree = true; const r = await invoke(...args); assert.equal(r.exitCode, 0, r.stdout);
      assert.deepEqual(JSON.parse(r.stdout!).pairs, [{ a: "L1", b: "L2", count: null, relationship: "same_worktree" }]);
      for (const value of [root, primary.id, child.id, record.hostId, described.token, described.sources, base, "identifiers"]) assert.ok(!r.stdout!.includes(value));
      assert.deepEqual(modes, ["validate", "collect", "validate"]); assert.equal(invocations.length, 3); assert.deepEqual(inventory(), before);
    });
    await t.test("wrong caller token never dispatches collection or adopts returned token", async () => {
      reset(); const bad = [...args]; bad[1] = "0".repeat(64); const r = await invoke(...bad, "--identifiers");
      assert.equal(r.exitCode, 1); assert.deepEqual(JSON.parse(r.stdout!), { version: 1, outcome: "unavailable", code: "binding_changed" });
      assert.deepEqual(modes, ["validate"]); assert.equal(invocations.length, 1); assert.deepEqual(inventory(), before);
    });
    await t.test("closing roster change withholds real collected result and private map", async () => {
      reset(); changeAtClose = true; const r = await invoke(...args, "--identifiers"); assert.equal(r.exitCode, 1);
      assert.deepEqual(JSON.parse(r.stdout!), { version: 1, outcome: "unavailable", code: "unavailable_membership" });
      assert.deepEqual(modes, ["validate", "collect"]); assert.equal(invocations.length, 2); assert.deepEqual(inventory(), before);
    });
  } finally { await dispose?.(); rmSync(root, { recursive: true, force: true }); }
});
