import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, realpath, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { JSDOM } from "jsdom";
import { createFakePluginHost } from "@get-bb/plugin-sdk/testing";
import plugin, { type LoopView } from "./server.ts";
import { detailsSchema } from "./status-details.ts";
import { writeStandIn } from "./stand-in.ts";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://example.com" });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, IS_REACT_ACT_ENVIRONMENT: true });
Object.defineProperty(globalThis, "navigator", { value: dom.window.navigator, configurable: true });
const { cleanup } = await import("@testing-library/react");
const { loadPluginApp, renderSlot } = await import("@get-bb/plugin-sdk/testing/app");
const app = await loadPluginApp(() => import("./app.tsx"));

async function projected(command: unknown, present = true) {
  const dir = await realpath(await mkdtemp(join(tmpdir(), "freshness-command-")));
  const program = join(dir, "fictional-status");
  const agent = { adapter: "bb", bbThread: "thr_example" };
  const status = { loop: "example-loop", target: "primary", controlState: "enabled", control: {}, window: "open", state: {}, primaryAgent: agent, targetAgent: agent,
    buildFreshness: { state: "older", text: "Different supervisor build", action: "Review the supervisor before restarting it.", ...(present ? { command } : {}) } };
  // This stand-in emits JSON only. None of the command strings is executed.
  await writeStandIn(program, `#!/bin/sh\ncat <<'JSON'\n${JSON.stringify(status)}\nJSON\n`);
  const { bb, harness } = createFakePluginHost({ pluginId: "keepgoing", settings: { keepgoingPath: program, configs: join(dir, "looptender.yaml") } });
  try {
    await plugin(bb);
    return await harness.behavior.callRpc("forThread", { threadId: "thr_example" }) as { loops: LoopView[]; errors: string[] };
  } finally { await harness.lifecycle.dispose(); await rm(dir, { recursive: true, force: true }); }
}
let sequence = 0;
async function rendered(result: { loops: LoopView[]; errors: string[] }, check: (ui: ReturnType<typeof renderSlot>) => void) {
  assert.deepEqual(result.errors, []);
  assert.equal(result.loops.length, 1);
  const ui = renderSlot(app.threadContextCardRows[0]!, { threadId: `thr_command_${++sequence}`, projectId: "proj_example", environment: null }, { rpc: { forThread: () => result } });
  try { await ui.findByText("Different supervisor build"); check(ui); }
  finally { ui.lifecycle.unmount(); cleanup(); }
}

test("whole freshness commands survive status projection, SDK RPC and rendered code beyond 400 characters", async () => {
  const commands = [
    `looptender daemon-shutdown -c '/fictional/${"long folder/".repeat(45)}looptender.yaml'`,
    `  looptender daemon-shutdown -c '/fictional/${"é漢😀/".repeat(90)}a'\\''b $HOME \`literal\` <tag> &.yaml'  `,
    "x".repeat(4092) + "😀",
    "looptender daemon-shutdown -c 'fictional\nindented\tpath.yaml'",
  ];
  for (const command of commands) {
    const result = await projected(command);
    assert.equal(result.loops[0]?.details?.buildFreshness?.command, command, "projection must preserve the complete executable string");
    await rendered(result, ui => {
      const code = ui.container.querySelector('[aria-label="Build"] code') as HTMLElement;
      assert.equal(code?.textContent, command);
      assert.equal(code.style.whiteSpace, "pre-wrap", "copyable whitespace is rendered without collapse");
      assert.equal(ui.container.querySelector('[aria-label="Build"] tag'), null, "command is text, not markup");
      assert.equal(ui.queryByRole("button", { name: /restart|update|shutdown|copy/i }), null, "display never executes the command");
    });
  }
});

test("oversized or malformed freshness commands are omitted whole with recovery guidance", async () => {
  const cases = [
    ["x".repeat(4093) + "😀", "too_large"], ["漢".repeat(1366), "too_large"],
    [42, "invalid"], [null, "invalid"], ["", "invalid"], [" \t\n", "invalid"], ["bad\u0000command", "invalid"], ["bad\u001bcommand", "invalid"], ["bad\ud800command", "invalid"],
  ] as const;
  for (const [command, reason] of cases) {
    const result = await projected(command);
    const freshness = result.loops[0]?.details?.buildFreshness;
    assert.ok(freshness, "bad command must not erase the useful freshness summary");
    assert.equal(Object.hasOwn(freshness, "command"), false, "no prefix, ellipsis or raw malformed value crosses RPC");
    assert.equal(freshness.commandUnavailable, reason);
    await rendered(result, ui => {
      assert.equal(ui.container.querySelector('[aria-label="Build"] code'), null);
      const text = ui.getByLabelText("Build").textContent!;
      assert.match(text, /Command omitted/); assert.match(text, /looptender status --json/); assert.match(text, /this loop/);
      assert.equal(text.includes("x".repeat(100)), false); assert.equal(text.includes("bad"), false);
    });
  }
});

test("an absent command stays absent with the existing action, without an omission warning", async () => {
  const result = await projected(undefined, false);
  assert.equal(result.loops[0]!.details!.buildFreshness!.commandUnavailable, undefined);
  await rendered(result, ui => { assert.equal(ui.container.querySelector('[aria-label="Build"] code'), null); assert.doesNotMatch(ui.getByLabelText("Build").textContent!, /Command omitted/); });
});


test("the RPC contract rejects contradictory and invalid whole-command payloads", () => {
  const base = { readAt: "2026-01-01T00:00:00Z", completed: false, targetThread: null, targetAdapter: "bb", targetConfigured: true, runtime: null, daemon: null, lastCheck: null };
  const parse = (fields: object) => detailsSchema.safeParse({ ...base, buildFreshness: { state: "older", text: "Different build", ...fields } });
  assert.equal(parse({ command: "x".repeat(4092) + "😀" }).success, true);
  assert.equal(parse({ commandUnavailable: "too_large" }).success, true);
  for (const fields of [{ command: "漢".repeat(1366) }, { command: "bad\ud800" }, { command: "" }, { command: "whole", commandUnavailable: "invalid" }, { commandUnavailable: "invented" }]) {
    assert.equal(parse(fields).success, false);
  }
});
