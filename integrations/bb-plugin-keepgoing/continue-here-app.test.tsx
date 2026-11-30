import { test } from "node:test";
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://example.com" });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, IS_REACT_ACT_ENVIRONMENT: true });
Object.defineProperty(globalThis, "navigator", { value: dom.window.navigator, configurable: true });
const { fireEvent, cleanup, waitFor } = await import("@testing-library/react");
const { loadPluginApp, renderSlot } = await import("@get-bb/plugin-sdk/testing/app");
const app = await loadPluginApp(() => import("./app.tsx"));

// A thread made with BB's "Continue from" a supervised thread whose loop is held there.
const predecessor = { configPath: "/private/example/coordinator/looptender.yaml", loop: "example-coordinator", displayName: "Example Coordinator", controlState: "awaiting user", threadId: "thr_earlier" };
const candidates = [
  { configPath: "/private/example/other/looptender.yaml", loop: "other-loop", sameProject: true, controlState: "paused", archived: false },
  { configPath: predecessor.configPath, loop: predecessor.loop, displayName: predecessor.displayName, sameProject: true, controlState: "awaiting user", archived: false, threadId: "thr_earlier" },
];
function rpc(over: { lineage?: unknown; predecessor?: () => unknown } = {}) {
  const setupCalls: string[] = [];
  let predecessorCalls = 0;
  return {
    setupCalls, get predecessorCalls() { return predecessorCalls; },
    rpc: {
      forThread: () => ({ loops: [], errors: [] }),
      transfer: () => ({ ok: true, message: "No moves", choices: [] }),
      attachment: () => ({ ok: true, candidates: [], message: "r" }),
      setup: (input: unknown) => { setupCalls.push((input as { action: string }).action); return { ok: true, message: "No saved setup", threadTitle: "Example coordinator · Codex", continuationCandidates: candidates, predecessor }; },
      newThread: () => ({ ok: true, message: "", outcome: { state: "none", message: "" } }),
      lineage: () => over.lineage ?? { child: false },
      predecessor: () => { predecessorCalls++; return over.predecessor ? over.predecessor() : { predecessor }; },
    },
  };
}
let n = 0;
const seg = app.threadContextSegments[0]!;
const props = () => ({ threadId: `thr_continue_${++n}`, projectId: "proj_example", environment: null, segments: [], isExpanded: true, onToggle() {} });

test("the banner on a thread continued from a supervised one names the loop and offers continuing it here, not the generic entry", async () => {
  const fake = rpc();
  const ui = renderSlot({ component: seg.summary }, props(), { rpc: fake.rpc });
  try {
    const chip = await ui.findByRole("button", { name: "looptender: continue Example Coordinator here" });
    assert.match(chip.getAttribute("title") ?? "", /supervises the thread this one was continued from \(awaiting user\)/);
    assert.equal(ui.queryByText("Add to Looptender"), null);
  } finally { ui.lifecycle.unmount(); cleanup(); }
});

test("expanded, it says where the loop is and opens Continue existing with that loop chosen; nothing is created without the person", async () => {
  const fake = rpc();
  const ui = renderSlot({ component: seg.details! }, props(), { rpc: fake.rpc });
  try {
    const region = await ui.findByRole("region", { name: "Continue Example Coordinator here" });
    assert.match(region.textContent ?? "", /This thread was continued from an earlier thread\. Loop Example Coordinator \(example-coordinator\) supervises that thread \(awaiting user\), not this one\./);
    assert.equal(ui.getByRole("link", { name: "an earlier thread" }).getAttribute("href"), "#thread-thr_earlier");
    fireEvent.click(ui.getByRole("button", { name: "Continue Example Coordinator here" }));
    const tab = await ui.findByRole("tab", { name: /Continue existing/ });
    await waitFor(() => assert.equal(tab.getAttribute("aria-selected"), "true"));
    const select = ui.getByRole("combobox", { name: "Loop to continue" }) as HTMLSelectElement;
    assert.equal(select.value, predecessor.configPath);
    assert.ok(fake.setupCalls.every(a => a === "inspect"), `only inspected: ${fake.setupCalls.join(",")}`);
    // The person may still choose a new loop instead.
    fireEvent.click(ui.getByRole("tab", { name: "New loop" }));
    assert.equal(ui.getByRole("tab", { name: "New loop" }).getAttribute("aria-selected"), "true");
  } finally { ui.lifecycle.unmount(); cleanup(); }
});

test("the thread card says the same and carries the same action", async () => {
  const fake = rpc();
  const ui = renderSlot(app.threadContextCardRows[0]!, { threadId: `thr_continue_${++n}`, projectId: "proj_example", environment: null }, { rpc: fake.rpc });
  try {
    await ui.findByText("looptender: Example Coordinator is on an earlier thread");
    assert.ok(ui.getByRole("button", { name: "Continue Example Coordinator here" }));
    assert.equal(ui.queryByRole("button", { name: "Add to Looptender" }), null);
  } finally { ui.lifecycle.unmount(); cleanup(); }
});

test("a child lane is never offered a predecessor, and is not even asked", async () => {
  const fake = rpc({ lineage: { child: true, coveredBy: { threadId: "thr_parent", loop: "example-parent" } } });
  const ui = renderSlot({ component: seg.summary }, props(), { rpc: fake.rpc });
  try {
    await ui.findByText("Covered by example-parent");
    assert.equal(ui.queryByText(/continue .* here/), null);
    assert.equal(fake.predecessorCalls, 0);
  } finally { ui.lifecycle.unmount(); cleanup(); }
});

test("without an established predecessor the banner stays as today, and a failed lookup falls back to it", async () => {
  for (const answer of [() => ({}), () => { throw new Error("down"); }]) {
    const fake = rpc({ predecessor: answer });
    const ui = renderSlot({ component: seg.summary }, props(), { rpc: fake.rpc });
    try { await ui.findByRole("button", { name: "Add to Looptender" }); } finally { ui.lifecycle.unmount(); cleanup(); }
  }
});

test("nothing about setup is drawn while the predecessor is pending", async () => {
  let release: () => void = () => {};
  const gate = new Promise<void>(r => { release = r; });
  const fake = rpc({ predecessor: () => gate.then(() => ({ predecessor })) });
  const ui = renderSlot({ component: seg.summary }, props(), { rpc: fake.rpc });
  try {
    await new Promise(r => setTimeout(r, 300));
    assert.equal(ui.queryByText("Add to Looptender"), null, "the generic entry never flashes in first");
    release();
    await ui.findByRole("button", { name: "looptender: continue Example Coordinator here" });
  } finally { ui.lifecycle.unmount(); cleanup(); }
});
