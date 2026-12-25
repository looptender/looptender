import { test } from "node:test";
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import { idBeside, labelOf, tellApart } from "./loop-label.ts";
import type { AttachableLoop, Recognition } from "./attach-contract.ts";
import type { SetupPlan, SetupResult } from "./setup-contract.ts";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://example.com" });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, IS_REACT_ACT_ENVIRONMENT: true });
Object.defineProperty(globalThis, "navigator", { value: dom.window.navigator, configurable: true });
const { fireEvent, cleanup, render, within } = await import("@testing-library/react");
const { loadPluginApp, renderSlot } = await import("@get-bb/plugin-sdk/testing/app");
const { SetupPanel } = await import("./setup-panel.tsx");
const app = await loadPluginApp(() => import("./app.tsx"));

const NAME = "Example Notes · Coordinator";
const OLD = "example-notes-coordinator-oldprovider-2";
const OTHER = "example-notes-coordinator-r3";
const base = { note: null, target: "primary", supervising: true, lastState: null, lastSendAttemptAt: "0001-01-01T00:00:00Z", checkedAt: null, handoffs: 0, fallbacks: null, controlState: "enabled" };
const loop = (id: string, displayName?: string, over: object = {}) => ({ ...base, loop: id, configPath: `/example/${id}/looptender.yaml`, ...(displayName ? { displayName } : {}), ...over });
const failing = { details: { readAt: "2026-01-01T00:00:00Z", completed: false, targetThread: null, targetAdapter: "bb", targetConfigured: true, lastCheck: null, runtime: null, daemon: null, failedChecks: 2 } };

let n = 0;
type Surface = "card" | "summary" | "details";
function show(surface: Surface, rpc: object) {
  const props = { threadId: `thr_label_${++n}`, projectId: "proj_example", environment: null };
  const segment = app.threadContextSegments[0]!;
  return surface === "card"
    ? renderSlot(app.threadContextCardRows[0]!, props, { rpc: rpc as never })
    : renderSlot({ component: segment[surface]! }, { ...props, segments: [], isExpanded: true, onToggle() {} }, { rpc: rpc as never });
}
const listed = (loops: object[]) => ({ forThread: () => ({ loops, errors: [] }) });
const outsideDetails = (container: HTMLElement): string => {
  const copy = container.cloneNode(true) as HTMLElement;
  copy.querySelectorAll("details").forEach(d => d.remove());
  return `${copy.textContent} ${[...copy.querySelectorAll("[title], [aria-label]")].map(e => `${e.getAttribute("title")} ${e.getAttribute("aria-label")}`).join(" ")}`;
};

test("an ID stands beside a shown name only when a loop with another ID shows the same name", () => {
  const a = { loop: "example-a", displayName: "Example" }, b = { loop: "example-b", displayName: "Example" }, c = { loop: "example-c" };
  assert.equal(labelOf(a, [a, c]), "Example");
  assert.equal(labelOf(a, [a, b]), "Example (example-a)");
  assert.equal(labelOf(b, [a, b]), "Example (example-b)");
  assert.equal(labelOf(c, [a, b, c]), "example-c");
  assert.equal(idBeside(a, [a, { ...a }]), "", "the same ID twice tells nothing apart");
  assert.equal(labelOf({ loop: "Example" }, [a]), "Example");
  assert.equal(labelOf(a, [a, { loop: "Example" }]), "Example (example-a)");
});

test("labels that would read the same get what tells them apart, and the others are left alone", () => {
  assert.deepEqual(tellApart(["a1", "a2", "b1"], x => x[0]!, x => x), ["a · a1", "a · a2", "b"]);
  assert.deepEqual(tellApart([], String, String), []);
});

test("card and banner show only the shown name, with the ID on one selectable line in closed Details", async () => {
  for (const surface of ["card", "details"] as const) {
    const ui = show(surface, listed([loop(OLD, NAME)]));
    try {
      const region = await ui.findByRole("region", { name: `Loop ${NAME}` });
      assert.equal(outsideDetails(ui.container).includes(OLD), false, surface);
      const id = within(region).getByText(OLD);
      assert.equal(id.closest("li")!.textContent, `Loop ID: ${OLD}`);
      assert.equal(id.closest("details")!.open, false);
      assert.match(id.getAttribute("style") ?? "", /user-select: text/);
      assert.ok(within(region).getByRole("button", { name: `Pause ${NAME}` }));
    } finally { ui.lifecycle.unmount(); cleanup(); }
  }
});

test("two loops with one shown name show both IDs in the heading, the controls and the banner's warnings", async () => {
  const loops = [loop(OLD, NAME, failing), loop(OTHER, NAME, failing), loop("example-plain", undefined, failing)];
  for (const surface of ["card", "details"] as const) {
    const ui = show(surface, listed(loops));
    try {
      await ui.findByRole("region", { name: `Loop ${NAME} · reference 1` });
      const text = outsideDetails(ui.container);
      for (const [i, id] of [OLD, OTHER].entries()) {
        assert.ok(text.includes(`${NAME} · reference ${i + 1} (${id})`), `${surface} ${id}`);
        assert.ok(ui.getByRole("button", { name: `Pause ${NAME} (${id})` }));
      }
      assert.ok(ui.getByRole("region", { name: "Loop example-plain" }));
      assert.ok(ui.getByRole("button", { name: "Pause example-plain" }));
      assert.equal(text.includes("(example-plain)"), false);
    } finally { ui.lifecycle.unmount(); cleanup(); }
  }
  const chip = show("summary", listed(loops));
  try {
    await chip.findByRole("button", { name: "looptender: 3 matching loops" });
    const said = chip.getAllByRole("status").map(e => e.textContent ?? "");
    for (const start of [`${NAME} (${OLD}) · `, `${NAME} (${OTHER}) · `, "example-plain · "]) assert.ok(said.some(s => s.startsWith(start)), start);
  } finally { chip.lifecycle.unmount(); cleanup(); }
});

test("a loop without a shown name keeps its ID as its name", async () => {
  const ui = show("details", listed([loop("example-plain")]));
  try {
    const region = await ui.findByRole("region", { name: "Loop example-plain" });
    assert.ok(within(region).getByText("Loop example-plain"));
    assert.equal(within(region).getByText("example-plain").closest("li")!.textContent, "Loop ID: example-plain");
  } finally { ui.lifecycle.unmount(); cleanup(); }
});

test("registered loops show the ID only beside a repeated shown name, attachable, supervising or idle", async () => {
  const row = (digit: string, id: string, over: object = {}) => ({ registryId: `loop_${digit.repeat(32)}`, loop: id, displayName: NAME, controlState: "enabled", attachable: false, ...over });
  const rpc = (recognized: Recognition["recognized"], attachable?: AttachableLoop) => ({
    ...listed([]), lineage: () => ({ child: false }), predecessor: () => ({}),
    discoverAttachable: () => ({ recognition: { recognized, complete: true }, ...(attachable ? { attachable } : {}) }),
  });
  for (const state of ["enabled", "stop requested"]) {
    const alone = show("card", rpc([row("1", OLD, { controlState: state })]));
    try {
      await alone.findByText(NAME);
      assert.equal(alone.container.textContent!.includes(OLD), false, state);
    } finally { alone.lifecycle.unmount(); cleanup(); }
  }
  const first = { registryId: `loop_${"1".repeat(32)}`, loop: OLD, displayName: NAME, controlState: "enabled" };
  const single = show("card", rpc([row("1", OLD, { attachable: true })], first));
  try {
    await single.findByRole("button", { name: "Attach existing loop" });
    assert.ok(single.getByText(NAME)); assert.equal(single.container.textContent!.includes(OLD), false);
  } finally { single.lifecycle.unmount(); cleanup(); }
  const both = show("card", rpc([row("1", OLD, { attachable: true }), row("2", OTHER)], first));
  try {
    await both.findByRole("button", { name: "Attach existing loop" });
    assert.ok(both.getByText(`${NAME} (${OLD})`)); assert.ok(both.getByText(`${NAME} (${OTHER})`));
  } finally { both.lifecycle.unmount(); cleanup(); }
});

test("the predecessor line names the earlier loop without its ID", async () => {
  for (const via of ["declared", "fork"] as const) for (const surface of ["card", "details", "summary"] as const) {
    const ui = show(surface, { ...listed([]), lineage: () => ({ child: false }), discoverAttachable: () => ({ recognition: { recognized: [], complete: true } }), predecessor: () => ({ predecessor: { threadId: "thr_earlier_example", loop: OLD, displayName: NAME, configPath: "/example/looptender.yaml", controlState: "paused", via } }) });
    try {
      await ui.findByRole("button", { name: surface === "summary" ? `looptender: continue ${NAME} here` : `Continue ${NAME} here` });
      assert.equal(ui.container.innerHTML.includes(OLD), false, `${via} ${surface}`);
    } finally { ui.lifecycle.unmount(); cleanup(); }
  }
});

test("a lane names its parent's loop by the shown name, and by the ID when there is none or it cannot be read", async () => {
  const parent = { child: true, coveredBy: { threadId: "thr_parent_example", loop: OLD } };
  const cases: [string, () => object][] = [
    [NAME, () => ({ loops: [loop("example-first"), loop(OLD, NAME)], errors: [] })],
    [OLD, () => ({ loops: [loop(OLD)], errors: [] })],
    [OLD, () => { throw new Error("down"); }],
  ];
  for (const [name, answer] of cases) for (const surface of ["card", "details", "summary"] as const) {
    const ui = show(surface, { forThread: ({ threadId }: { threadId: string }) => threadId === "thr_parent_example" ? answer() : { loops: [], errors: [] }, lineage: () => parent, discoverAttachable: () => ({ recognition: { recognized: [], complete: true } }) });
    try {
      if (surface === "summary") await ui.findByRole("button", { name: `Covered by ${name}` });
      else assert.equal((await ui.findByRole("link", { name })).getAttribute("href"), "#thread-thr_parent_example");
      if (name === NAME) assert.equal(ui.container.innerHTML.includes(OLD), false, surface);
    } finally { ui.lifecycle.unmount(); cleanup(); }
  }
});

test("the setup form lists shown names, adds IDs to a repeated one, and keeps the new loop's ID in the closed details", async () => {
  const candidate = (id: string, displayName?: string) => ({ configPath: `/example/${id}/looptender.yaml`, loop: id, ...(displayName ? { displayName } : {}), project: "example", sameProject: true, controlState: "paused", archived: false });
  const plan: SetupPlan = { loop: "example-new", displayName: "Example Plan", project: "/example/project", configPath: "/example/new/looptender.yaml", stateDir: "/example/state", threadId: "thr_example", withGoal: true, provider: "codex", limits: { interval: "10m", stallAfter: "15m", wakeEvery: "30m", maxNudges: 2, maxReprompts: 3, backoff: "2m" } };
  const call = async (input: { action: string }): Promise<SetupResult> => input.action === "preview"
    ? { ok: true, message: "Preview only", plan, ticket: "t1" }
    : input.action === "create"
      ? { ok: true, message: "Saved disabled", record: { id: "example-record", project: plan.project, loop: plan.loop, configPath: plan.configPath, threadId: "thr_example", projectId: "proj_example", provider: "codex", hostId: "host_example", environmentId: "env_example" }, canStart: true, checks: [] }
      : { ok: true, message: "Nothing set up yet", continuationCandidates: [candidate(OLD, NAME), candidate(OTHER, NAME), candidate("example-solo", "Example Solo"), candidate("example-plain")] };
  const ui = render(<SetupPanel threadId="thr_example" call={call as never} onChanged={() => {}} />);
  try {
    fireEvent.click(await ui.findByRole("tab", { name: /Continue existing/ }));
    const options = within(await ui.findByRole("combobox", { name: "Loop to continue" })).getAllByRole("option").map(o => o.textContent);
    assert.deepEqual(options.slice(1), [`${NAME} (${OLD}) · paused`, `${NAME} (${OTHER}) · paused`, "Example Solo · paused", "example-plain · paused"]);
    fireEvent.click(ui.getByRole("tab", { name: /New loop/ }));
    fireEvent.change(ui.getByLabelText("Loop name"), { target: { value: "Example Plan" } });
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    const preview = within(await ui.findByRole("group", { name: "Setup preview" }));
    assert.ok(preview.getByText("Example Plan"));
    assert.equal(preview.getByText("example-new").closest("details")!.open, false);
  } finally { cleanup(); }
});
