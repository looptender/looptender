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
const predecessor = { configPath: "/private/example/coordinator/looptender.yaml", loop: "example-coordinator", displayName: "Example Coordinator", controlState: "awaiting user", via: "fork", threadId: "thr_earlier" };
const candidates = [
  { configPath: "/private/example/other/looptender.yaml", loop: "other-loop", sameProject: true, controlState: "paused", archived: false },
  { configPath: predecessor.configPath, loop: predecessor.loop, displayName: predecessor.displayName, sameProject: true, controlState: "awaiting user", archived: false, threadId: "thr_earlier" },
];
function rpc(over: { lineage?: unknown; predecessor?: () => unknown; fresh?: unknown; checked?: boolean; loops?: object[] } = {}) {
  const setupCalls: string[] = [];
  const inspects: Array<Record<string, unknown>> = [];
  let predecessorCalls = 0;
  return {
    setupCalls, inspects, get predecessorCalls() { return predecessorCalls; },
    rpc: {
      forThread: () => ({ loops: over.loops ?? [], errors: [] }),
      transfer: () => ({ ok: true, message: "No moves", choices: [] }),
      attachment: () => ({ ok: true, candidates: [], message: "r" }),
      // The form's own inspect answers the predecessor fresh, and only when asked.
      setup: (input: unknown) => {
        const i = input as { action: string; predecessor?: true };
        setupCalls.push(i.action);
        if (i.action === "inspect") inspects.push(i);
        const fresh = "fresh" in over ? over.fresh : predecessor;
        return { ok: true, message: "No saved setup", threadTitle: "Example coordinator · Codex", continuationCandidates: candidates, ...(i.predecessor && fresh ? { predecessor: fresh } : {}), ...(i.predecessor ? { predecessorChecked: over.checked ?? true } : {}) };
      },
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
    assert.match(chip.getAttribute("title") ?? "", /supervises the thread this one was forked from \(awaiting user\)/);
    assert.equal(ui.queryByText("Add to Looptender"), null);
  } finally { ui.lifecycle.unmount(); cleanup(); }
});

test("expanded, it says where the loop is and opens Continue existing with that loop chosen; nothing is created without the person", async () => {
  const fake = rpc();
  const ui = renderSlot({ component: seg.details! }, props(), { rpc: fake.rpc });
  try {
    const region = await ui.findByRole("region", { name: "Example Coordinator on an earlier thread" });
    assert.match(region.textContent ?? "", /This thread was forked from an earlier thread\. Loop Example Coordinator \(example-coordinator\) supervises that thread \(awaiting user\), not this one\./);
    assert.equal(ui.getByRole("link", { name: "an earlier thread" }).getAttribute("href"), "#thread-thr_earlier");
    fireEvent.click(ui.getByRole("button", { name: "Continue Example Coordinator here" }));
    const tab = await ui.findByRole("tab", { name: /Continue existing/ });
    await waitFor(() => assert.equal(tab.getAttribute("aria-selected"), "true"));
    const select = ui.getByRole("combobox", { name: "Loop to continue" }) as HTMLSelectElement;
    assert.equal(select.value, predecessor.configPath);
    assert.ok(fake.setupCalls.every(a => a === "inspect"), `only inspected: ${fake.setupCalls.join(",")}`);
    assert.equal(fake.inspects.length, 1, "the collapsed different-loop form is not mounted, so it does not inspect");
    assert.equal(fake.inspects[0]!.predecessor, true, "the form asks afresh");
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

test("a stale banner answer never preselects: the form's fresh check wins", async () => {
  const other = { configPath: candidates[0]!.configPath, loop: "other-loop", controlState: "paused", via: "fork", threadId: "thr_earlier" };
  for (const fresh of [null, other]) {
    const fake = rpc({ fresh });
    const ui = renderSlot({ component: seg.details! }, props(), { rpc: fake.rpc });
    try {
      fireEvent.click(await ui.findByRole("button", { name: "Continue Example Coordinator here" }));
      await ui.findByText(/That loop no longer continues here, so none is chosen/);
      assert.equal(ui.getByRole("tab", { name: "New loop" }).getAttribute("aria-selected"), "true");
      assert.equal(ui.queryByRole("combobox", { name: "Loop to continue" }), null);
    } finally { ui.lifecycle.unmount(); cleanup(); }
  }
});

test("the thread's own loop wins: no predecessor is asked or offered", async () => {
  const own = { loop: "own-loop", configPath: "/private/example/own/looptender.yaml", controlState: "enabled", note: null, target: "primary", supervising: true, lastState: null, lastSendAttemptAt: "0001-01-01T00:00:00Z", checkedAt: null, handoffs: 0, fallbacks: null, referenceSource: "plugin_setting",
    details: { readAt: "2026-01-01T00:00:00Z", completed: false, targetThread: "thr_example", targetAdapter: "bb", targetConfigured: true, runtime: null, daemon: null, lastCheck: null } };
  const fake = rpc({ loops: [own] });
  const ui = renderSlot({ component: seg.summary }, props(), { rpc: fake.rpc });
  try {
    await ui.findByRole("button", { name: /^looptender: enabled/ });
    await new Promise(r => setTimeout(r, 200));
    assert.equal(ui.queryByText(/continue .* here/), null);
    assert.equal(fake.predecessorCalls, 0);
  } finally { ui.lifecycle.unmount(); cleanup(); }
});

test("a failed refresh after an offer returns the banner to the generic entry", async () => {
  let calls = 0;
  const fake = rpc({ predecessor: () => { calls++; if (calls > 1) throw new Error("down"); return { predecessor }; } });
  const realNow = Date.now;
  const ui = renderSlot({ component: seg.summary }, props(), { rpc: fake.rpc });
  try {
    await ui.findByRole("button", { name: "looptender: continue Example Coordinator here" });
    // Past the offer's refresh age; the next 5 s tick asks again and fails.
    Date.now = () => realNow() + 31_000;
    await ui.findByRole("button", { name: "Add to Looptender" }, { timeout: 10_000 });
    assert.ok(calls >= 2);
  } finally { Date.now = realNow; ui.lifecycle.unmount(); cleanup(); }
});

test("a handoff thread a held loop declared as its successor is offered it, in the declaration's words", async () => {
  const declared = { ...predecessor, via: "declared" };
  const fake = rpc({ predecessor: () => ({ predecessor: declared }) });
  const ui = renderSlot({ component: seg.details! }, props(), { rpc: fake.rpc });
  try {
    const region = await ui.findByRole("region", { name: "Example Coordinator on an earlier thread" });
    assert.match(region.textContent ?? "", /Loop Example Coordinator \(example-coordinator\), on an earlier thread, declares this thread as the one its work was handed to\. It is awaiting user and does not supervise this thread\./);
    assert.ok(ui.getByRole("button", { name: "Continue Example Coordinator here" }));
  } finally { ui.lifecycle.unmount(); cleanup(); }
});

test("an open Continue form, and what was typed in it, survive a later check that fails", async () => {
  let calls = 0;
  const fake = rpc({ predecessor: () => { calls++; if (calls > 1) throw new Error("down"); return { predecessor }; } });
  const realNow = Date.now;
  const ui = renderSlot({ component: seg.details! }, props(), { rpc: fake.rpc });
  try {
    fireEvent.click(await ui.findByRole("button", { name: "Continue Example Coordinator here" }));
    const name = await ui.findByRole("textbox", { name: "Loop name" }) as HTMLInputElement;
    fireEvent.change(name, { target: { value: "typed-by-person" } });
    Date.now = () => realNow() + 31_000;
    await waitFor(() => assert.ok(calls >= 2), { timeout: 10_000 });
    await new Promise(r => setTimeout(r, 100));
    assert.equal((ui.getByRole("textbox", { name: "Loop name" }) as HTMLInputElement).value, "typed-by-person");
    assert.equal(fake.inspects.length, 1, "the form was not remounted");
  } finally { Date.now = realNow; ui.lifecycle.unmount(); cleanup(); }
});

test("when the form's own check fails it says the loop could not be confirmed, not that it moved", async () => {
  const fake = rpc({ fresh: null, checked: false });
  const ui = renderSlot({ component: seg.details! }, props(), { rpc: fake.rpc });
  try {
    fireEvent.click(await ui.findByRole("button", { name: "Continue Example Coordinator here" }));
    await ui.findByText(/Could not confirm that loop still continues here, so none is chosen/);
    assert.equal(ui.queryByText(/no longer continues here/), null);
  } finally { ui.lifecycle.unmount(); cleanup(); }
});

test("one Continue form per thread: the other surface says where it is open", async () => {
  const fake = rpc();
  const p = props();
  const banner = renderSlot({ component: seg.details! }, p, { rpc: fake.rpc });
  const card = renderSlot(app.threadContextCardRows[0]!, { threadId: p.threadId, projectId: "proj_example", environment: null }, { rpc: fake.rpc });
  try {
    await card.findByRole("button", { name: "Continue Example Coordinator here" });
    fireEvent.click(await banner.findByRole("button", { name: "Continue Example Coordinator here" }));
    await banner.findByRole("textbox", { name: "Loop name" });
    await card.findByText("Continuing Example Coordinator in the banner above the composer.");
    assert.equal(card.container.querySelector('input[aria-label="Loop name"]'), null, "no second form in the card");
  } finally { banner.lifecycle.unmount(); card.lifecycle.unmount(); cleanup(); }
});

test("once the thread has a loop, the open Continue form is ended and does not come back later", async () => {
  const own = { loop: "own-loop", configPath: "/private/example/own/looptender.yaml", controlState: "disabled", note: null, target: "primary", supervising: true, lastState: null, lastSendAttemptAt: "0001-01-01T00:00:00Z", checkedAt: null, handoffs: 0, fallbacks: null, referenceSource: "plugin_setting",
    details: { readAt: "2026-01-01T00:00:00Z", completed: false, targetThread: "thr_example", targetAdapter: "bb", targetConfigured: true, runtime: null, daemon: null, lastCheck: null } };
  let loops: object[] = [];
  const fake = rpc();
  const thread = { ...fake.rpc, forThread: () => ({ loops, errors: [] }) };
  const p = props();
  const ui = renderSlot({ component: seg.details! }, p, { rpc: thread });
  try {
    fireEvent.click(await ui.findByRole("button", { name: "Continue Example Coordinator here" }));
    await ui.findByRole("textbox", { name: "Loop name" });
  } finally { ui.lifecycle.unmount(); cleanup(); }
  loops = [own];
  const withLoop = renderSlot({ component: seg.details! }, p, { rpc: thread });
  try { await withLoop.findByRole("region", { name: "Loop own-loop" }, { timeout: 10_000 }); } finally { withLoop.lifecycle.unmount(); cleanup(); }
  loops = [];
  const after = renderSlot({ component: seg.details! }, p, { rpc: thread });
  try {
    await after.findByRole("button", { name: "Continue Example Coordinator here" }, { timeout: 10_000 });
    assert.equal(after.container.querySelector('input[aria-label="Loop name"]'), null, "the old form is not reopened");
  } finally { after.lifecycle.unmount(); cleanup(); }
});
