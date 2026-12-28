import { test } from "node:test";
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://example.com" });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, IS_REACT_ACT_ENVIRONMENT: true });
Object.defineProperty(globalThis, "navigator", { value: dom.window.navigator, configurable: true });
const { cleanup, within } = await import("@testing-library/react");
const { loadPluginApp, renderSlot } = await import("@get-bb/plugin-sdk/testing/app");
const app = await loadPluginApp(() => import("./app.tsx"));
const caller = "asked through the BB plugin as thread thr_example1, which BB does not confirm";
const details = { readAt: "2026-12-27T09:00:00Z", completed: false, targetThread: "thr_example1", targetAdapter: "bb", targetConfigured: true, lastCheck: null, runtime: null, daemon: { state: "responsive" },
  completionRequest: { state: "pending", text: `completion was requested and is not recorded yet; ${caller}` },
  awaitRequest: { state: "pending", text: `a hold for a person was requested and is not set yet; ${caller}` } };
const loop = { loop: "example-app", configPath: "/private/example/looptender.yaml", controlState: "enabled", note: null, target: "primary", supervising: true, lastState: "ok", lastSendAttemptAt: null, checkedAt: null, handoffs: 0, fallbacks: null, referenceSource: "plugin_setting", details };
const rpc = { rpc: { forThread: () => ({ loops: [loop], errors: [] }) } };

test("the thread's card and banner show both request lines outside the closed Details", async () => {
  for (const [name, show] of [
    ["card", () => renderSlot(app.threadContextCardRows[0]!, { threadId: "thr_example1", projectId: "proj_example", environment: null }, rpc)],
    ["banner", () => renderSlot({ component: app.threadContextSegments[0]!.details! }, { threadId: "thr_example1", projectId: "proj_example", environment: null, segments: [], isExpanded: true, onToggle() {} }, rpc)],
  ] as const) {
    const ui = show();
    try {
      const why = within(await ui.findByRole("list", { name: "Why" }));
      for (const line of [`Request: ${details.awaitRequest.text}`, `Completion request: ${details.completionRequest.text}`]) assert.equal(why.getByText(line).closest("details"), null, `${name}: ${line}`);
    } finally { ui.lifecycle.unmount(); cleanup(); }
  }
});
