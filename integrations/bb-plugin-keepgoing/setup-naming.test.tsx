import { test } from "node:test";
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import type { SetupResult } from "./setup-contract.ts";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://example.com" });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, IS_REACT_ACT_ENVIRONMENT: true });
Object.defineProperty(globalThis, "navigator", { value: dom.window.navigator, configurable: true });
const { render, fireEvent, waitFor, cleanup } = await import("@testing-library/react");
const { SetupPanel } = await import("./setup-panel.tsx");

const NAME = "Example Notes · Coordinator (Codex)";
const OLD = "Set up the notes repository";
const plan = { loop: "example-notes-coordinator", displayName: NAME, project: "/work/example-notes", configPath: "/private/example-notes-coordinator/keepgoing.yaml", stateDir: "/private/example-notes-coordinator/state", threadId: "thr_example", provider: "codex", limits: { interval: "5m", wakeEvery: "1h", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3 } };
const record = { id: "example-record", loop: plan.loop, configPath: plan.configPath, threadId: plan.threadId, project: plan.project, provider: plan.provider, environmentId: "env_example", projectId: "proj_example", hostId: "host_example" };

type Sent = Record<string, unknown> & { action: string };
function harness(opts: { lane?: boolean; created?: Partial<SetupResult>; candidates?: SetupResult["continuationCandidates"] } = {}) {
  const sent: Sent[] = [];
  const call = async (input: Sent): Promise<SetupResult> => {
    sent.push(structuredClone(input));
    if (input.action === "inspect") return { ok: true, message: "No loop is set up for this thread yet.", conversation: "unknown", threadTitle: OLD, threadMeta: { provider: "codex" }, naming: { bbProject: "example-notes", folder: "example-notes", lane: opts.lane ?? false }, continuationCandidates: opts.candidates ?? [] };
    if (input.action === "preview") return { ok: true, message: "Preview only", plan: { ...plan, loop: String(input.name), displayName: String(input.displayName) }, ticket: "example-ticket" };
    if (input.action === "create") return { ok: true, message: "Saved disabled", record, canStart: true, checks: [], ...opts.created };
    if (input.action === "retitle") return { ok: true, record, title: { outcome: "set", to: NAME }, message: `The thread's title is “${NAME}”.` };
    return { ok: true, message: "" };
  };
  return { sent, call };
}

test("a top-level thread starts as a coordinator, with the rule's name, ID and title change", async () => {
  const h = harness();
  const ui = render(<SetupPanel threadId="thr_example" call={h.call} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    assert.equal((ui.getByRole("radio", { name: "A coordinator" }) as HTMLInputElement).checked, true);
    assert.equal((ui.getByLabelText("Loop name") as HTMLInputElement).value, NAME);
    assert.ok(ui.getByText(/From BB's project “example-notes”, the role and this thread's provider\./));
    assert.ok(ui.getAllByText("example-notes-coordinator").length > 0);
    assert.equal((ui.getByRole("checkbox", { name: "Set the thread's title to match" }) as HTMLInputElement).checked, true);
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText("Preview only");
    const preview = h.sent.find(s => s.action === "preview")!;
    assert.equal(preview.name, "example-notes-coordinator");
    assert.equal(preview.displayName, NAME);
    assert.equal(preview.title, undefined);
    assert.ok(ui.getByText(new RegExp(`${OLD} → ${NAME.replace(/[()]/g, "\\$&")}`)));
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByText("Saved disabled");
    const create = h.sent.find(s => s.action === "create")!;
    assert.deepEqual(create.title, { from: OLD, to: NAME });
    assert.deepEqual(create.appForm, { form: "add" });
    assert.equal(create.projectSpelling, undefined);
  } finally { cleanup(); }
});

test("an edited name that does not fit is explained, blocks preview until chosen, and never changes the ID", async () => {
  const h = harness();
  const ui = render(<SetupPanel threadId="thr_example" call={h.call} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    fireEvent.change(ui.getByLabelText("Loop name"), { target: { value: "Example Nots - Coordinator" } });
    const warn = ui.getByRole("alert", { name: "Name check" });
    assert.match(warn.textContent ?? "", /The separator is “-”, not “·”\./);
    assert.match(warn.textContent ?? "", /BB’s project is “example-notes”/);
    assert.match(warn.textContent ?? "", /The provider is missing; this thread runs on Codex\./);
    assert.equal((ui.getByRole("button", { name: "Preview setup" }) as HTMLButtonElement).disabled, true);
    fireEvent.click(ui.getByRole("button", { name: "Keep my name" }));
    assert.equal(ui.queryByRole("alert", { name: "Name check" }), null);
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText("Preview only");
    const preview = h.sent.find(s => s.action === "preview")!;
    assert.equal(preview.name, "example-notes-coordinator");
    assert.equal(preview.displayName, "Example Nots - Coordinator");
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByText("Saved disabled");
    const create = h.sent.find(s => s.action === "create")!;
    assert.deepEqual(create.title, { from: OLD, to: "Example Nots - Coordinator" });
    assert.equal(create.projectSpelling, undefined);
  } finally { cleanup(); }
});

test("one click puts the proposed name back; another remembers a different project name", async () => {
  const h = harness();
  const ui = render(<SetupPanel threadId="thr_example" call={h.call} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    fireEvent.change(ui.getByLabelText("Loop name"), { target: { value: "Example Nots - Coordinator" } });
    fireEvent.click(ui.getByRole("button", { name: `Use ${NAME}` }));
    assert.equal((ui.getByLabelText("Loop name") as HTMLInputElement).value, NAME);
    fireEvent.change(ui.getByLabelText("Loop name"), { target: { value: "Field Notes · Coordinator (Codex)" } });
    fireEvent.click(ui.getByRole("button", { name: "Use “Field Notes” for this project" }));
    assert.equal(ui.queryByRole("alert", { name: "Name check" }), null);
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText("Preview only");
    assert.equal(h.sent.find(s => s.action === "preview")!.name, "field-notes-coordinator");
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByText("Saved disabled");
    assert.equal(h.sent.find(s => s.action === "create")!.projectSpelling, "Field Notes");
  } finally { cleanup(); }
});

test("a different spelling of the project fits and is remembered", async () => {
  const h = harness();
  const ui = render(<SetupPanel threadId="thr_example" call={h.call} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    fireEvent.change(ui.getByLabelText("Loop name"), { target: { value: "Example notes · Coordinator (Codex)" } });
    assert.equal(ui.queryByRole("alert", { name: "Name check" }), null);
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText("Preview only");
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByText("Saved disabled");
    assert.equal(h.sent.find(s => s.action === "create")!.projectSpelling, "Example notes");
  } finally { cleanup(); }
});

test("a lane starts as one task, named project · title, and its title is left alone", async () => {
  const h = harness({ lane: true });
  const ui = render(<SetupPanel threadId="thr_example" call={h.call} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    assert.equal((ui.getByRole("radio", { name: "One task" }) as HTMLInputElement).checked, true);
    assert.equal((ui.getByLabelText("Loop name") as HTMLInputElement).value, `Example Notes · ${OLD}`);
    assert.equal(ui.queryByRole("checkbox", { name: "Set the thread's title to match" }), null);
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText("Preview only");
    assert.match(String(h.sent.find(s => s.action === "preview")!.name), /^example-notes-[a-z0-9]{4}$/);
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByText("Saved disabled");
    const create = h.sent.find(s => s.action === "create")!;
    assert.equal(create.title, undefined);
    assert.equal(create.appForm, undefined);
  } finally { cleanup(); }
});

test("unticking the title box sends no title", async () => {
  const h = harness();
  const ui = render(<SetupPanel threadId="thr_example" call={h.call} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    fireEvent.click(ui.getByRole("checkbox", { name: "Set the thread's title to match" }));
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText("Preview only");
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByText("Saved disabled");
    assert.equal(h.sent.find(s => s.action === "create")!.title, undefined);
  } finally { cleanup(); }
});

test("a title left alone after the review offers Try again, which asks only for that title", async () => {
  const h = harness({ created: { title: { outcome: "changed", to: NAME }, message: "Saved disabled. The thread's title was left as it is." } });
  let changed = 0;
  const ui = render(<SetupPanel threadId="thr_example" call={h.call} onChanged={() => changed++} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText("Preview only");
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByRole("button", { name: "Try again" });
    fireEvent.click(ui.getByRole("button", { name: "Try again" }));
    await waitFor(() => assert.ok(h.sent.some(s => s.action === "retitle")));
    const retitle = h.sent.find(s => s.action === "retitle")!;
    assert.deepEqual(retitle, { action: "retitle", threadId: "thr_example", title: { from: OLD, to: NAME }, appForm: { form: "add" } });
    await waitFor(() => assert.equal(ui.queryByRole("button", { name: "Try again" }), null));
    assert.ok(changed >= 1);
  } finally { cleanup(); }
});

test("a second live coordinator in the project gets the next number", async () => {
  const h = harness({ candidates: [{ configPath: "/private/one/keepgoing.yaml", loop: "example-notes-coordinator", displayName: "Example Notes · Coordinator (Claude Code)", sameProject: true, controlState: "enabled", archived: false }] });
  const ui = render(<SetupPanel threadId="thr_example" call={h.call} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    assert.equal((ui.getByLabelText("Loop name") as HTMLInputElement).value, "Example Notes · Coordinator 2 (Codex)");
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText("Preview only");
    assert.equal(h.sent.find(s => s.action === "preview")!.name, "example-notes-coordinator-2");
  } finally { cleanup(); }
});

test("continuing a coordinator keeps its name with this thread's provider and takes the next -r ID", async () => {
  const h = harness({ candidates: [{ configPath: "/private/old/keepgoing.yaml", loop: "example-notes-coordinator", displayName: "Example Notes · Coordinator (Claude Code)", sameProject: true, controlState: "paused", archived: false }] });
  const ui = render(<SetupPanel threadId="thr_example" call={h.call} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    fireEvent.click(ui.getByRole("tab", { name: /Continue existing/ }));
    fireEvent.change(ui.getByLabelText("Loop to continue"), { target: { value: "/private/old/keepgoing.yaml" } });
    assert.equal((ui.getByLabelText("Loop name") as HTMLInputElement).value, NAME);
    assert.equal(ui.queryByRole("radio", { name: "A coordinator" }), null);
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText("Preview only");
    const preview = h.sent.find(s => s.action === "preview")!;
    assert.equal(preview.name, "example-notes-coordinator-r2");
    assert.equal(preview.displayName, NAME);
    assert.equal(preview.title, undefined);
  } finally { cleanup(); }
});
