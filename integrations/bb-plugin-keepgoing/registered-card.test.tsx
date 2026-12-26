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
const unknownId = "loop_ffffffffffffffffffffffffffffffff";
const unattachable: Recognition = { recognized: [{ ...coordinator, attachable: false, reason: "fallbacks" }], complete: true };
const attachable: Recognition = { recognized: [{ ...coordinator, attachable: true }], complete: true };
const unreadable: Recognition = { recognized: [], complete: false, unreadable: [{ registryId: unknownId, kind: "unknown" }] };
const namedUnreadable: Recognition = { recognized: [], complete: false, unreadable: [{ registryId: coordinator.registryId, kind: "named", loop: "example-coordinator" }] };
const stopped: Recognition = { recognized: [{ ...coordinator, controlState: "stop requested", attachable: false, reason: "owner" }], complete: true };
const stoppedAttachable: Recognition = { recognized: [{ ...coordinator, controlState: "disabled", attachable: true }], complete: true };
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
const detailsOf = (recognition: Recognition, extra: Record<string, unknown> = {}) =>
  renderSlot({ component: app.threadContextSegments[0]!.details! }, { threadId: `thr_registered_${++n}`, projectId: "proj_example", environment: null, segments: [], isExpanded: true, onToggle() {} }, { rpc: rpcFor(recognition, extra) });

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

test("an unreadable loop that could be for this thread is one short line; ids and commands stay closed, Add stays", async () => {
  let calls = 0;
  const ui = card(unreadable, { discoverAttachable: () => { calls++; return { recognition: unreadable }; } });
  try {
    const line = await ui.findByText("1 registered loop on this device could not be read. It could be for this thread.");
    assert.equal(line.closest("details"), null);
    const details = ui.getByText("Details").closest("details")!;
    assert.equal(details.open, false);
    for (const inside of [ui.getByText(unknownId), ui.getByText("looptender client status --id ID"), ui.getByText("looptender registry remove --id ID"), ui.getByRole("button", { name: "Check again", hidden: true })]) assert.equal(inside.closest("details"), details);
    assert.equal(ui.queryByRole("status", { name: "Status freshness" }), null);
    assert.ok(ui.getByRole("button", { name: "Add to Looptender" }));
    assert.equal(ui.queryByText(/supervise/), null);
    const before = calls;
    fireEvent.click(ui.getByRole("button", { name: "Check again", hidden: true }));
    await waitFor(() => assert.ok(calls > before));
  } finally { ui.lifecycle.unmount(); cleanup(); }
});

test("registrations with no files left say they cannot act on this thread, beside one that could", async () => {
  const missing = Array.from({ length: 12 }, (_, i) => ({ registryId: `loop_${String(i).padStart(32, "0")}`, kind: "missing" as const }));
  const ui = card({ recognized: [], complete: false, unreadable: missing });
  try {
    const line = await ui.findByText("12 registered loops on this device have no files left, so none can act on this thread.");
    assert.equal(line.closest("details"), null);
    assert.equal(ui.queryByText(/could be for this thread/), null);
    assert.ok(ui.getByText("and 2 more"));
    assert.ok(ui.getByText(/drive that is not connected/));
  } finally { ui.lifecycle.unmount(); cleanup(); }
  const both = card({ recognized: [], complete: false, unreadable: [missing[0]!, ...unreadable.unreadable!] });
  try {
    assert.equal((await both.findByText(/It could be for this thread/)).closest("details"), null);
    assert.ok(both.getByText(/1 registered loop on this device has no files left/).closest("details"));
  } finally { both.lifecycle.unmount(); cleanup(); }
});

test("an unreadable loop recorded for this thread is announced in the open on every surface, with its loop ID in the details, a lane and an earlier thread included", async () => {
  const heading = "A loop for this thread could not be read";
  const lane = { lineage: () => ({ child: true }) };
  const earlier = { predecessor: () => ({ predecessor: { threadId: "thr_earlier_example", loop: "earlier-loop", configPath: "/private/earlier-loop/looptender.yaml", controlState: "paused", via: "fork" } }) };
  for (const extra of [{}, lane, earlier]) for (const show of [card, detailsOf]) {
    const ui = show(namedUnreadable, extra);
    try {
      const h = await ui.findByText(heading);
      assert.equal(h.closest("details"), null);
      assert.equal(h.parentElement!.querySelector("p")!.textContent, "It may still supervise this thread. Find out why it cannot be read before you add another loop.");
      const id = ui.getByText("Loop ID: example-coordinator").closest("details")!;
      assert.equal(id.open, false);
      const outside = h.parentElement!.cloneNode(true) as HTMLElement;
      outside.querySelectorAll("details").forEach(d => d.remove());
      assert.equal(outside.textContent!.includes("example-coordinator"), false);
      assert.ok(ui.getByText(`looptender client status --id ${coordinator.registryId}`));
      assert.equal(ui.queryByText(/registry remove/), null);
      assert.equal(ui.queryByRole("region", { name: "Registered loops unreadable" }), null);
    } finally { ui.lifecycle.unmount(); cleanup(); }
  }
});

test("a held loop recorded for this thread says how it is held, not that it may supervise; a completed one stays in the count", async () => {
  const show = (state: "paused" | "stopped" | "awaiting" | "disabled" | "completed") => card({ recognized: [], complete: false, unreadable: [{ registryId: coordinator.registryId, kind: "named", loop: "example-coordinator", state }] });
  for (const [state, words] of [["paused", "is paused"], ["stopped", "is stopped"], ["awaiting", "is waiting for a person"], ["disabled", "is switched off"]] as const) {
    const ui = show(state);
    try {
      const line = await ui.findByText(`It ${words}, so it is not supervising this thread now. Find out why it cannot be read before you add another loop.`);
      assert.equal(line.closest("details"), null);
    } finally { ui.lifecycle.unmount(); cleanup(); }
  }
  const done = show("completed");
  try {
    await done.findByText("1 registered loop on this device could not be read. It could be for this thread.");
    assert.equal(done.queryByText("A loop for this thread could not be read"), null);
  } finally { done.lifecycle.unmount(); cleanup(); }
});

test("a registry that cannot be listed says one of its loops could be for this thread", async () => {
  const ui = card({ recognized: [], complete: false });
  try {
    await ui.findByText("The registered loops on this device could not be listed. One of them could be for this thread.");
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

test("a stopped or disabled registered loop never makes the card say supervised; Add stays, and Attach when it can attach", async () => {
  const ui = card(stopped);
  try {
    await ui.findByText(/It is not supervising this thread/);
    assert.ok(ui.getByRole("button", { name: "Add to Looptender" }));
    assert.equal(ui.queryByText("This thread is supervised by a registered loop"), null);
  } finally { ui.lifecycle.unmount(); cleanup(); }
  const attach = card(stoppedAttachable);
  try {
    await attach.findByRole("button", { name: "Attach existing loop" });
    assert.ok(attach.getByRole("button", { name: "Add to Looptender" }));
  } finally { attach.lifecycle.unmount(); cleanup(); }
  const chip = banner(stopped, "summary");
  try {
    await chip.findByRole("button", { name: "Add to Looptender" });
  } finally { chip.lifecycle.unmount(); cleanup(); }
});

test("a thread whose host is not connected says so and does not claim the registry was unreadable", async () => {
  const ui = card({ recognized: [], complete: false, unchecked: "host" });
  try {
    await ui.findByText(/Registered loops were not checked: this thread's host is not connected/);
    assert.equal(ui.queryByText(/could not be read/), null);
  } finally { ui.lifecycle.unmount(); cleanup(); }
});
