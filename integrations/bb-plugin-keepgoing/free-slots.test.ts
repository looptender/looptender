import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, mkdir, rm, writeFile, readdir } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createFakePluginHost } from "@get-bb/plugin-sdk/testing";
import plugin from "./server.ts";
import { hostContract } from "./host-contract.ts";
import { setupDirectoryOnHost } from "./setup-presence-host.ts";

const rec = (id: string, loop: string, hostId: string) => ({ id, loop, threadId: `thr_${id}`, environmentId: "env_example", projectId: "proj_example", hostId, project: "/projects/example", provider: "codex", configPath: `/private/example/${loop}/looptender.yaml` });

// Each fictional host answers for the directories it holds; host_down cannot be reached.
function fixture(present: Record<string, "present" | "absent" | "unknown">) {
  const asked: string[] = [];
  const { bb, harness } = createFakePluginHost({ pluginId: "keepgoing", settings: { configs: "", keepgoingPath: "fictional-unused-program" },
    experimental_callHostRpc: async ({ method, input, hostId }) => {
      if (method !== "setupDirectory") throw new Error(`unexpected host call ${method}`);
      const { record } = hostContract.setupDirectory.input.parse(input);
      asked.push(`${hostId}:${record.loop}`);
      if (hostId === "host_down") throw new Error("host unavailable");
      if (hostId !== record.hostId) throw new Error("asked the wrong host");
      return { directory: present[record.loop] ?? "unknown" };
    },
  });
  return { bb, harness, asked };
}

test("free-slots drops only references whose loop directory its own host reports absent", async () => {
  const { bb, harness, asked } = fixture({ gone: "absent", here: "present", unsure: "unknown", "gone-elsewhere": "absent", moving: "absent" });
  try {
    await plugin(bb);
    const saved = [rec("a", "gone", "host_a"), rec("b", "here", "host_a"), rec("c", "unsure", "host_b"), rec("d", "gone-elsewhere", "host_down"), rec("e", "moving", "host_b")];
    const move = { record: saved[4], destination: { threadId: "thr_destination", environmentId: "env_example", projectId: "proj_example", hostId: "host_b", project: "/projects/example", provider: "codex" }, bin: "fictional-unused-program" };
    await bb.storage.kv.set("setups.v1", saved);
    await bb.storage.kv.set("moves.v1", [move]);
    const out = await harness.behavior.runCli(["free-slots"]);
    assert.equal(out.exitCode, 0);
    const text = String(out.stdout);
    assert.match(text, /^gone\tfreed$/m);
    assert.match(text, /^here\tkept: its directory exists$/m);
    assert.match(text, /^unsure\tkept: could not tell whether its directory exists$/m);
    assert.match(text, /^gone-elsewhere\tkept: its host could not be asked$/m);
    assert.match(text, /^moving\tkept: a move is pending$/m);
    assert.match(text, /Freed 1 of 5 checked; 4 of 32 setup slots in use\. Nothing was deleted\./);
    assert.deepEqual((await bb.storage.kv.get("setups.v1") as Array<{ id: string }>).map(r => r.id), ["b", "c", "d", "e"]);
    assert.deepEqual(await bb.storage.kv.get("moves.v1"), [move]);
    assert.ok(!asked.includes("host_b:moving"), "a setup with a pending move is not asked about");
    assert.ok(!text.includes("/private/example"), "no configuration path is printed");
  } finally { await harness.lifecycle.dispose(); }
});

test("free-slots with a loop name checks only that loop's setups, and an unknown name changes nothing", async () => {
  const { bb, harness, asked } = fixture({ gone: "absent", other: "absent" });
  try {
    await plugin(bb);
    await bb.storage.kv.set("setups.v1", [rec("a", "gone", "host_a"), rec("b", "other", "host_a")]);
    const out = await harness.behavior.runCli(["free-slots", "gone"]);
    assert.equal(out.exitCode, 0);
    assert.deepEqual(asked, ["host_a:gone"]);
    assert.deepEqual((await bb.storage.kv.get("setups.v1") as Array<{ id: string }>).map(r => r.id), ["b"]);
    const none = await harness.behavior.runCli(["free-slots", "missing"]);
    assert.equal(none.exitCode, 1); assert.match(String(none.stderr), /No saved setup named missing/);
    assert.equal((await harness.behavior.runCli(["free-slots", "gone", "extra"])).exitCode, 2);
    assert.deepEqual((await bb.storage.kv.get("setups.v1") as Array<{ id: string }>).map(r => r.id), ["b"]);
  } finally { await harness.lifecycle.dispose(); }
});

test("the host check says absent only when the loop directory does not exist, and touches nothing", async () => {
  const root = await mkdtemp(join(tmpdir(), "free-slots-"));
  try {
    const loop = join(root, "example-loop");
    await mkdir(loop); await writeFile(join(loop, "looptender.yaml"), "fictional: true\n");
    assert.deepEqual(await setupDirectoryOnHost(join(loop, "looptender.yaml")), { directory: "present" });
    // The configuration file alone missing is not a gone loop: its directory is still there.
    assert.deepEqual(await setupDirectoryOnHost(join(loop, "renamed.yaml")), { directory: "present" });
    assert.deepEqual(await setupDirectoryOnHost(join(root, "gone-loop", "looptender.yaml")), { directory: "absent" });
    // A missing parent (say, a volume not mounted now) is not a gone loop.
    assert.deepEqual(await setupDirectoryOnHost(join(root, "unmounted-volume", "gone-loop", "looptender.yaml")), { directory: "unknown" });
    assert.deepEqual(await setupDirectoryOnHost("relative/looptender.yaml"), { directory: "unknown" });
    assert.deepEqual(await setupDirectoryOnHost("/looptender.yaml"), { directory: "unknown" });
    const denied = Object.assign(new Error("denied"), { code: "EACCES" });
    assert.deepEqual(await setupDirectoryOnHost(join(loop, "looptender.yaml"), async () => { throw denied; }), { directory: "unknown" });
    assert.deepEqual((await readdir(loop)).sort(), ["looptender.yaml"]);
  } finally { await rm(root, { recursive: true, force: true }); }
});
