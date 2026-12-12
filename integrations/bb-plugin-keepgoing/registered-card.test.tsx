import { test } from "node:test";
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import type { Recognition } from "./attach-contract.ts";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://example.com" });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, IS_REACT_ACT_ENVIRONMENT: true });
Object.defineProperty(globalThis, "navigator", { value: dom.window.navigator, configurable: true });

const { cleanup, fireEvent, waitFor } = await import("@testing-library/react");
const { loadPluginApp, renderSlot } = await import("@get-bb/plugin-sdk/testing/app");
const app = await loadPluginApp(() => import("./app.tsx"));

const coordinator = { registryId: "loop_0123456789abcdef0123456789abcdef", loop: "example-coordinator", displayName: "Example coordinator", controlState: "enabled" };
const unattachable: Recognition = { recognized: [{ ...coordinator, attachable: false, reason: "fallbacks" }], complete: true };
const attachable: Recognition = { recognized: [{ ...coordinator, attachable: true }], complete: true };
const unreadable: Recognition = { recognized: [], complete: false, unreadable: ["example-gone"] };
const none: Recognition = { recognized: [], complete: true };

let n = 0;
const rpcFor = (recognition: Recognition | "reject", extra: Record<string, unknown> = {}) => ({
  forThread: () => ({ loops: [], errors: [] }),
  discoverAttachable: () => recognition === "reject" ? Promise.reject(new Error("rpc down")) : ({ ...(recognition.recognized[0]?.attachable ? { attachable: coordinator } : {}), recognition }),
  lineage: () => ({ child: false }),
  predecessor: () => ({}),
  ...extra,
});
const card = (recognition: Recognition | "reject", extra: Record<string, unknown> = {}) =>
  renderSlot(app.threadContextCardRows[0]!, { threadId: `thr_registered_${++n}`, projectId: "proj_example", environment: null }, { rpc: rpcFor(recognition, extra) });
const banner = (recognition: Recognition | "reject", part: "summary" | "details") =>
  renderSlot({ component: part === "summary" ? app.threadContextSegments[0]!.summary : app.threadContextSegments[0]!.details! }, { threadId: `thr_registered_${++n}`, projectId: "proj_example", environment: null, segments: [], isExpanded: true, onToggle() {} }, { rpc: rpcFor(recognition) });

test("observed case: a registered active loop with no plugin reference never shows Add to Looptender on the card", async () => {
  const ui = card(unattachable);
  try {
    await ui.findByText("This thread is supervised by a registered loop");
    assert.ok(ui.getByText(/fallbacks or follows a route list/));
    assert.equal(ui.queryByRole("button", { name: "Add to Looptender" }), null);
    assert.equal(ui.queryByText(/Set up a loop for this thread anyway/), null);
  } finally { ui.lifecycle.unmount(); cleanup(); }
});

test("an attachable registered loop offers Attach and nothing that sets up a new loop", async () => {
  const ui = card(attachable);
  try {
    await ui.findByRole("button", { name: "Attach existing loop" });
    assert.equal(ui.queryByRole("button", { name: "Add to Looptender" }), null);
    assert.equal(ui.queryByText("This thread is supervised by a registered loop"), null, "the attach card already names the loop");
  } finally { ui.lifecycle.unmount(); cleanup(); }
});

test("registered loops that cannot be read hide the new setup and offer to check again", async () => {
  let calls = 0;
  const ui = card(unreadable, { discoverAttachable: () => { calls++; return { recognition: unreadable }; } });
  try {
    await ui.findByText("looptender could not read every registered loop");
    assert.ok(ui.getByText(/Could not read: example-gone/));
    assert.equal(ui.queryByRole("button", { name: "Add to Looptender" }), null);
    const before = calls;
    fireEvent.click(ui.getByRole("button", { name: "Check again" }));
    await waitFor(() => assert.ok(calls > before));
  } finally { ui.lifecycle.unmount(); cleanup(); }
});

test("an unsupervised thread still offers Add to Looptender once the registry answered", async () => {
  const ui = card(none);
  try {
    await ui.findByRole("button", { name: "Add to Looptender" });
  } finally { ui.lifecycle.unmount(); cleanup(); }
});

test("a failed registry lookup leaves the entry to the server, which checks again before creating", async () => {
  const ui = card("reject");
  try {
    await ui.findByRole("button", { name: "Add to Looptender" });
  } finally { ui.lifecycle.unmount(); cleanup(); }
});

test("the banner chip names the registered loop instead of Add to Looptender", async () => {
  const summary = banner(unattachable, "summary");
  try {
    await summary.findByRole("button", { name: "looptender: Example coordinator · enabled · not attached" });
    assert.equal(summary.queryByText("Add to Looptender"), null);
  } finally { summary.lifecycle.unmount(); cleanup(); }
  const details = banner(unattachable, "details");
  try {
    await details.findByText("This thread is supervised by a registered loop");
    assert.equal(details.queryByRole("button", { name: "Add to Looptender" }), null);
  } finally { details.lifecycle.unmount(); cleanup(); }
});

test("a lane named by a registered loop shows it rather than the quiet set-up-anyway entry", async () => {
  const ui = card(unattachable, { lineage: () => ({ child: true, coveredBy: { threadId: "thr_parent_example", loop: "parent-loop" } }) });
  try {
    await ui.findByText("This thread is supervised by a registered loop");
    assert.equal(ui.queryByText(/Set up a loop for this thread anyway/), null);
  } finally { ui.lifecycle.unmount(); cleanup(); }
});
