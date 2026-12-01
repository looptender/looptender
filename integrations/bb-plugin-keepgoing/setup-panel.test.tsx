import { test } from "node:test";
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import type { SetupResult } from "./setup-contract.ts";
import { refusalMessage } from "./setup-contract.ts";

// Every code the CLI's succession guard gives (control.SuccessionHold),
// written out here so dropping one from the plugin fails these tests.
const guardHoldCodes = ["unavailable", "restricted", "refused", "refusal_unrecovered", "unknown_outcome", "error", "deadline", "send_limit", "no_progress", "pending_transfer", "stopped", "paused", "completed", "waiting", "awaiting_person", "hold_origin_unknown"] as const;

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://example.com" });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, IS_REACT_ACT_ENVIRONMENT: true });
Object.defineProperty(globalThis, "navigator", { value: dom.window.navigator, configurable: true });
const { render, fireEvent, waitFor, cleanup } = await import("@testing-library/react");
const { SetupPanel } = await import("./setup-panel.tsx");
const plan = { loop: "example-loop", project: "/projects/example", configPath: "/private/example-loop/keepgoing.yaml", stateDir: "/private/example-loop/state", threadId: "thr_example", provider: "codex", limits: { interval: "5m", wakeEvery: "1h", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3 } };
const record = { id: "example-record", loop: plan.loop, configPath: plan.configPath, threadId: plan.threadId, project: plan.project, provider: plan.provider, environmentId: "env_example", projectId: "proj_example", hostId: "host_example" };

test("UI requires preview, create, and start clicks; task edits invalidate preview", async () => {
  const calls: string[] = [];
  let changed = 0;
  const call = async (input: { action: string }): Promise<SetupResult> => {
    calls.push(input.action);
    if (input.action === "preview") return { ok: true, message: "Preview only", plan, ticket: "example-ticket" };
    if (input.action === "create") return { ok: true, message: "Saved disabled", record, canStart: true, checks: [] };
    if (input.action === "start") return { ok: true, message: "Background supervision started", record, canStart: false };
    return { ok: true, message: "No loop is set up for this thread yet." };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call} onChanged={() => changed++} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    fireEvent.click(ui.getByRole("radio", { name: "Write my own task" }));
    fireEvent.change(ui.getByLabelText("Task and completion criteria"), { target: { value: "Fictional task" } });
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText("Preview only");
    assert.ok(ui.getByText(plan.configPath));
    fireEvent.change(ui.getByLabelText("Task and completion criteria"), { target: { value: "Revised fictional task" } });
    assert.equal(ui.queryByRole("button", { name: "Create setup" }), null);
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    assert.ok(!calls.includes("create"));
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByText("Saved disabled");
    assert.ok(!calls.includes("start")); assert.equal(ui.queryByLabelText("Task and completion criteria"), null);
    fireEvent.click(ui.getByRole("button", { name: "Start background supervision" }));
    await ui.findByText("Background supervision started");
    assert.equal(calls.filter(c => c === "start").length, 1); assert.equal(changed, 2);
    assert.equal(ui.queryByRole("button", { name: "Start background supervision" }), null);
  } finally { cleanup(); }
});

test("unverified saved setup shows diagnostics refresh without a start action", async () => {
  const ui = render(<SetupPanel threadId="thr_example" call={async () => ({ ok: true, record, canStart: false, message: "Target unavailable" })} onChanged={() => {}} />);
  try {
    await ui.findByText("Target unavailable");
    assert.ok(ui.getByRole("button", { name: "Refresh diagnostics" }));
    assert.equal(ui.queryByRole("button", { name: "Start background supervision" }), null);
  } finally { cleanup(); }
});

test("transport errors are visible and are never retried automatically", async () => {
  let calls = 0;
  const ui = render(<SetupPanel threadId="thr_example" call={async () => { calls++; throw new Error("fictional-private-error"); }} onChanged={() => {}} />);
  try {
    await waitFor(() => assert.ok(ui.getByRole("alert")));
    assert.equal(calls, 1); assert.ok(!ui.container.textContent?.includes("fictional-private-error"));
  } finally { cleanup(); }
});

test("lost creation response retains the destination without a replay button", async () => {
  const call = async (input: { action: string }): Promise<SetupResult> => {
    if (input.action === "preview") return { ok: true, plan, ticket: "example-ticket", message: "Preview only" };
    if (input.action === "create") throw new Error("lost response");
    return { ok: true, message: "No loop is set up for this thread yet." };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    fireEvent.click(ui.getByRole("radio", { name: "Write my own task" }));
    fireEvent.change(ui.getByLabelText("Task and completion criteria"), { target: { value: "Fictional task" } });
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByRole("alert");
    assert.ok(ui.getByText(plan.configPath));
    assert.equal(ui.queryByRole("button", { name: "Create setup" }), null);
    assert.equal(ui.queryByRole("button", { name: "Start background supervision" }), null);
  } finally { cleanup(); }
});

test("goal choice is explicit, invalidates preview on change, and shows recorded revision after create", async () => {
  const calls: Array<{ action: string; withGoal?: boolean }> = [];
  const call = async (input: { action: string; withGoal?: boolean }): Promise<SetupResult> => {
    calls.push(input);
    if (input.action === "preview") return { ok: true, message: "Preview only", plan: { ...plan, ...(input.withGoal ? { withGoal: true } : {}) }, ticket: "ticket" };
    if (input.action === "create") return { ok: true, record, canStart: true, message: "Saved disabled", goalState: "recorded", goal: { id: "goal_0123456789abcdef0123456789abcdef", revision: 1, state: "recorded" } };
    return { ok: true, message: "No loop is set up for this thread yet." };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    const choice = ui.getByRole("checkbox", { name: "Record a goal for this task" }) as HTMLInputElement;
    assert.equal(choice.checked, true);
    fireEvent.click(ui.getByRole("radio", { name: "Write my own task" }));
    fireEvent.change(ui.getByLabelText("Task and completion criteria"), { target: { value: "Fictional task and acceptance" } });
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText(/Recorded as goal revision 1/);
    assert.ok(ui.getByText(/Idle threads can wake on a check/));
    fireEvent.click(choice);
    assert.equal(ui.queryByRole("button", { name: "Create setup" }), null);
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText(/Copied into the wake instructions; no goal record/);
    assert.equal(calls.at(-1)?.withGoal, false);
    fireEvent.click(choice);
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByText(/Goal: goal_0123456789abcdef0123456789abcdef.*revision 1/);
    assert.equal(calls.at(-1)?.withGoal, true);
    assert.ok(!calls.some(c => c.action === "start"));
  } finally { cleanup(); }
});

test("keepgoing's refusal is shown in its words and the panel offers no way around it", async () => {
  const message = "looptender refused to set up this loop: loop other-loop already supervises this thread's session, and two loops on one session would both prompt it. Nothing was created. To have this thread supervised here instead, pause or disable other-loop first.";
  const call = async (input: { action: string }): Promise<SetupResult> => input.action === "preview"
    ? { ok: false, refused: { code: "second_loop_on_session", otherLoop: "other-loop" }, message }
    : { ok: true, message: "No loop is set up for this thread yet." };
  const ui = render(<SetupPanel threadId="thr_example" call={call} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    fireEvent.click(ui.getByRole("radio", { name: "Write my own task" }));
    fireEvent.change(ui.getByLabelText("Task and completion criteria"), { target: { value: "Fictional task" } });
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    assert.equal((await ui.findByRole("alert")).textContent, message);
    assert.equal(ui.queryByRole("button", { name: /Create|Start|anyway|override/i }), null);
    assert.ok(!ui.container.textContent?.includes("allow-second-loop"));
  } finally { ui.unmount(); cleanup(); }
});

test("the standard list is a choice only when offered, off by default, and its routes are shown before Create", async () => {
  const inputs: Record<string, unknown>[] = [];
  const routes = { list: "standard" as const, handoffOn: "rate_limit" as const, apply: [{ id: "codex-large", model: "example-large", group: "codex-large" }] };
  const call = (offered: boolean) => async (input: Record<string, unknown>): Promise<SetupResult> => {
    inputs.push(input);
    if (input.action === "preview") return { ok: true, message: "Preview only", plan: input.followStandard ? { ...plan, routes } : plan, ticket: "example-ticket" };
    return { ok: true, message: "No loop is set up for this thread yet.", ...(offered ? { standardRoutes: true as const } : {}) };
  };
  let ui = render(<SetupPanel threadId="thr_example" call={call(false)} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    assert.equal(ui.queryByLabelText("Follow my standard route list for handoffs"), null);
  } finally { cleanup(); }
  ui = render(<SetupPanel threadId="thr_example" call={call(true)} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    const box = ui.getByLabelText("Follow my standard route list for handoffs") as HTMLInputElement;
    assert.equal(box.checked, false);
    fireEvent.click(ui.getByRole("radio", { name: "Write my own task" }));
    fireEvent.change(ui.getByLabelText("Task and completion criteria"), { target: { value: "Fictional task" } });
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText("No fallbacks; automatic handoff is off.");
    assert.equal(inputs.at(-1)?.followStandard, undefined);
    fireEvent.click(box);
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText(/Handoff on a rate limit is turned on/);
    assert.equal(inputs.at(-1)?.followStandard, true);
    assert.ok(ui.getByText("codex-large: example-large, usage limit codex-large"));
    assert.ok(ui.getByRole("button", { name: "Create setup" }));
  } finally { cleanup(); }
});

test("Keep this conversation going is the default, needs no typing, and the preview shows the task", async () => {
  const seen: Array<Record<string, unknown>> = [];
  const call = async (input: Record<string, unknown>): Promise<SetupResult> => {
    seen.push(input);
    if (input.action === "preview") return { ok: true, message: "Preview only", plan, ticket: "example-ticket", task: "Built-in fictional task text" };
    return { ok: true, message: "No loop is set up for this thread yet.", conversation: "unknown" };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call as never} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    assert.equal((ui.getByRole("radio", { name: "Keep this conversation going" }) as HTMLInputElement).checked, true);
    assert.equal(ui.queryByLabelText("Task and completion criteria"), null);
    fireEvent.change(ui.getByLabelText("Anything to add?"), { target: { value: "Skip the docs" } });
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText("Preview only");
    assert.ok(ui.getByText("Built-in fictional task text"));
    const sent = seen.find(i => i.action === "preview")!;
    assert.equal(sent.mode, "conversation"); assert.equal(sent.note, "Skip the docs"); assert.equal("task" in sent, false);
    // Changing the note invalidates the preview, as editing the task does.
    fireEvent.change(ui.getByLabelText("Anything to add?"), { target: { value: "Other" } });
    assert.equal(ui.queryByRole("button", { name: "Create setup" }), null);
    // The second choice is the typed task, as before.
    fireEvent.click(ui.getByRole("radio", { name: "Write my own task" }));
    assert.ok(ui.getByLabelText("Task and completion criteria"));
    assert.equal((ui.getByRole("button", { name: "Preview setup" }) as HTMLButtonElement).disabled, true);
  } finally { cleanup(); }
});

test("a thread with no turn yet starts on the typed task and says why; a choice made by hand is kept", async () => {
  const call = async (): Promise<SetupResult> => ({ ok: true, message: "No loop is set up for this thread yet.", conversation: "none" });
  const ui = render(<SetupPanel threadId="thr_example" call={call as never} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    assert.equal((ui.getByRole("radio", { name: "Write my own task" }) as HTMLInputElement).checked, true);
    assert.ok(ui.getByText("This thread may not have started yet, so there may be nothing to continue. Write a task."));
    assert.ok(ui.getByLabelText("Task and completion criteria"));
    fireEvent.click(ui.getByRole("radio", { name: "Keep this conversation going" }));
    assert.ok(ui.getByLabelText("Anything to add?"));
    assert.equal(ui.queryByText(/may not have started yet/), null);
  } finally { cleanup(); }
});

test("on a thread with no turn yet, the typed task stays the default through preview and create", async () => {
  const seen: Array<Record<string, unknown>> = [];
  const call = async (input: Record<string, unknown>): Promise<SetupResult> => {
    seen.push(input);
    // Preview and create results carry no `conversation` field.
    if (input.action === "preview") return { ok: true, message: "Preview only", plan, ticket: "example-ticket" };
    if (input.action === "create") return { ok: true, message: "Saved disabled", record, canStart: true, checks: [] };
    return { ok: true, message: "No loop is set up for this thread yet.", conversation: "none" };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call as never} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    fireEvent.change(ui.getByLabelText("Task and completion criteria"), { target: { value: "Fictional task" } });
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText("Preview only");
    assert.equal((ui.getByRole("radio", { name: "Write my own task" }) as HTMLInputElement).checked, true);
    assert.ok(ui.getByLabelText("Task and completion criteria"));
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByText("Saved disabled");
    const create = seen.find(i => i.action === "create")!;
    assert.equal(create.mode, "own"); assert.equal(create.task, "Fictional task"); assert.equal("note" in create, false);
  } finally { cleanup(); }
});

test("takeover is off by default, can be checked on demand in Options, and toggled", async () => {
  const sent: Array<string | undefined> = [];
  const offer = { provider: "claude-code", model: "example-claude-model" };
  const call = async (input: { action: string; takeover?: "on" | "off" }): Promise<SetupResult> => {
    if (input.action !== "preview") return { ok: true, message: "No loop is set up for this thread yet." };
    sent.push(input.takeover);
    if (input.takeover === "on") {
      return {
        ok: true,
        message: "Preview with takeover",
        plan: { ...plan, takeover: { ...offer, permission: "accept-edits", text: "On a usage limit on codex: a new conversation on claude-code takes over." }, takeoverOffer: offer },
        ticket: "example-ticket",
      };
    }
    return { ok: true, message: "Preview without takeover", plan, ticket: "example-ticket" };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText("Preview without takeover");
    assert.ok(ui.getByText("No fallbacks; automatic handoff is off."));
    assert.equal(ui.queryByRole("checkbox", { name: "Take over on a usage limit" }), null);

    // Triggering on-demand takeover detection in Options runs detection and surfaces the offer checkbox.
    fireEvent.click(ui.getByRole("button", { name: "Check cross-provider takeover" }));
    await ui.findByText("Preview with takeover");
    assert.ok(ui.getByText("On a usage limit on codex: a new conversation on claude-code takes over."));
    const box = ui.getByRole("checkbox", { name: "Take over on a usage limit" }) as HTMLInputElement;
    assert.equal(box.checked, true);

    // Unchecking disables takeover and invalidates the preview; re-previewing skips detection.
    fireEvent.click(box);
    assert.equal(ui.queryByRole("button", { name: "Create setup" }), null, "turning it off invalidates the preview");
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText("Preview without takeover");
    assert.equal((ui.getByRole("checkbox", { name: "Take over on a usage limit" }) as HTMLInputElement).checked, false);
    assert.deepEqual(sent, ["off", "on", "off"]);
  } finally { cleanup(); }
});

test("checking cross-provider takeover when no other provider is usable says so without enabling takeover and Create uses off", async () => {
  const sent: Array<{ action: string; takeover?: "on" | "off" }> = [];
  const call = async (input: { action: string; takeover?: "on" | "off" }): Promise<SetupResult> => {
    if (input.action === "preview" || input.action === "create") sent.push({ action: input.action, takeover: input.takeover });
    if (input.action === "preview") return { ok: true, message: "Preview without takeover", plan, ticket: "example-ticket" };
    if (input.action === "create") return { ok: true, message: "Saved disabled", record, canStart: true, checks: [] };
    return { ok: true, message: "No loop is set up for this thread yet." };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    fireEvent.click(ui.getByRole("button", { name: "Check cross-provider takeover" }));
    await ui.findByText("No other usable takeover provider was found on this host.");
    assert.equal(ui.queryByRole("checkbox", { name: "Take over on a usage limit" }), null);
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByText("Saved disabled");
    assert.deepEqual(sent, [{ action: "preview", takeover: "on" }, { action: "create", takeover: "off" }]);
  } finally { cleanup(); }
});

const primaries = (ui: { container: HTMLElement }) => [...ui.container.querySelectorAll("button.primary")].map(b => b.textContent);

test("each step has exactly one prominent button, and the choices are form controls, not buttons", async () => {
  const call = async (input: { action: string }): Promise<SetupResult> => {
    if (input.action === "preview") return { ok: true, message: "Preview only", plan, ticket: "example-ticket" };
    if (input.action === "create") return { ok: true, message: "Saved disabled", record, canStart: true, checks: [] };
    if (input.action === "start") return { ok: true, message: "Background supervision started", record, canStart: false, started: true };
    return { ok: true, message: "Nothing set up yet" };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call} onChanged={() => {}} />);
  try {
    await ui.findByText("Nothing set up yet");
    assert.deepEqual(primaries(ui), ["Preview setup"]);
    // Selection is by radio and checkbox, grouped under headings; the only buttons are actions.
    assert.deepEqual([...ui.container.querySelectorAll("fieldset > legend")].map(l => l.textContent), ["What should the loop keep going?", "Options"]);
    assert.equal(ui.container.querySelectorAll("input[type=radio]").length, 2); // The goal choice and the idle spacing choice.
    // The goal, idle spacing and decisions record choices.
    assert.equal(ui.container.querySelectorAll("input[type=checkbox]").length, 3);
    assert.deepEqual([...ui.container.querySelectorAll('button:not([role="tab"])')].map(b => b.textContent), ["Check cross-provider takeover", "Preview setup"]);
    assert.deepEqual([...ui.container.querySelectorAll('[role="tab"]')].map(b => b.textContent), ["New loop", "Continue existing"]);
    assert.ok(ui.container.querySelector("label[for]"), "labelled fields");
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    assert.deepEqual(primaries(ui), ["Create setup"]);
    assert.ok(ui.getByText(/Create setup saves the configuration and leaves supervision switched off/));
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByText("Setup created, switched off");
    assert.ok(ui.getByText(/No\. The loop is saved switched off and sends nothing until it is started\./));
    assert.deepEqual(primaries(ui), ["Start background supervision"]);
    fireEvent.click(ui.getByRole("button", { name: "Start background supervision" }));
    await ui.findByText("Supervision started");
    assert.ok(ui.getByText(/background supervisor launched/)); assert.deepEqual(primaries(ui), ["Done"]);
  } finally { cleanup(); }
});

test("when another control starts the loop, the finished state points to it and offers no second Start", async () => {
  const ui = render(<SetupPanel threadId="thr_example" hideStart call={async (input: { action: string }): Promise<SetupResult> => input.action === "inspect" ? { ok: true, record, canStart: true, message: "Review the diagnostics" } : { ok: true, message: "x" }} onChanged={() => {}} />);
  try {
    await ui.findByText("Setup saved for this thread");
    assert.equal(ui.queryByRole("button", { name: "Start background supervision" }), null);
    assert.ok(ui.getByText(/start it with the looptender control at the top of this thread/));
  } finally { cleanup(); }
});

test("a lost request says which step, how long, and that a preview created nothing; only a lost creation says a setup may exist", async () => {
  let phase: "preview" | "create" = "preview";
  const call = async (input: { action: string }): Promise<SetupResult> => {
    if (input.action === "preview") { if (phase === "preview") throw Object.assign(new Error("PRIVATE text"), { name: "TimeoutError" }); return { ok: true, message: "Preview only", plan, ticket: "example-ticket" }; }
    if (input.action === "create") throw new Error("PRIVATE text");
    return { ok: true, message: "Nothing set up yet" };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call} onChanged={() => {}} />);
  try {
    await ui.findByText("Nothing set up yet");
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    const lost = await ui.findByRole("alert");
    assert.match(lost.textContent ?? "", /The preview did not finish: the request timed out after \d+ s\. Nothing was created; a preview never writes anything\./);
    assert.ok(!/may already exist/.test(ui.container.textContent ?? "")); assert.ok(!(ui.container.textContent ?? "").includes("PRIVATE"));
    phase = "create";
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await waitFor(() => assert.match(ui.getByRole("alert").textContent ?? "", /Creating the setup did not finish: the request to the plugin failed after \d+ s\. A switched-off setup named bb-thr-example may have been written/));
  } finally { cleanup(); }
});

test("human-readable loop names derive valid slugs automatically, and invalid names or custom slugs cannot be previewed", async () => {
  const seen: Array<Record<string, unknown>> = [];
  const call = async (input: Record<string, unknown>): Promise<SetupResult> => {
    seen.push(input);
    if (input.action === "preview") return { ok: true, message: "Preview only", plan: { ...plan, loop: String(input.name ?? plan.loop), ...(input.displayName ? { displayName: String(input.displayName) } : {}) }, ticket: "t1" };
    return { ok: true, message: "Nothing set up yet" };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call as never} onChanged={() => {}} />);
  try {
    await ui.findByText("Nothing set up yet");
    const nameInput = ui.getByLabelText("Loop name") as HTMLInputElement;
    const slugInput = ui.getByLabelText("Loop ID (slug)") as HTMLInputElement;
    // Readable human title with spaces, middle dot, parentheses, and uppercase works cleanly.
    fireEvent.change(nameInput, { target: { value: "Example · COORDINATOR (Antigravity)" } });
    assert.equal(nameInput.getAttribute("aria-invalid"), "false");
    assert.ok(ui.getByText((_, el) => el?.tagName === "SPAN" && el.textContent === "Loop ID (slug): example-coordinator"));
    assert.equal((ui.getByRole("button", { name: "Preview setup" }) as HTMLButtonElement).disabled, false);
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText("Example · COORDINATOR (Antigravity) (example-coordinator)");
    const preview = seen.find(i => i.action === "preview")!;
    assert.equal(preview.name, "example-coordinator");
    assert.equal(preview.displayName, "Example · COORDINATOR (Antigravity)");

    // Empty or punctuation-only name is rejected inline and disables preview.
    fireEvent.change(nameInput, { target: { value: "···" } });
    assert.ok(ui.getByText(/Include at least one ASCII letter or digit/));
    assert.equal((ui.getByRole("button", { name: "Preview setup" }) as HTMLButtonElement).disabled, true);
    assert.equal(nameInput.getAttribute("aria-invalid"), "true");

    // Non-ASCII display name works when a valid custom Loop ID (slug) is supplied in Options.
    fireEvent.change(nameInput, { target: { value: "日本語ループ" } });
    assert.equal((ui.getByRole("button", { name: "Preview setup" }) as HTMLButtonElement).disabled, true);
    fireEvent.change(slugInput, { target: { value: "jp-loop" } });
    assert.equal((ui.getByRole("button", { name: "Preview setup" }) as HTMLButtonElement).disabled, false);

    // Invalid custom Loop ID (slug) is rejected inline and disables preview.
    fireEvent.change(slugInput, { target: { value: "Bad Slug" } });
    assert.ok(ui.getByText(/Use lowercase letters, digits and hyphens, starting with a letter or digit/));
    assert.equal(slugInput.getAttribute("aria-invalid"), "true");
    assert.equal((ui.getByRole("button", { name: "Preview setup" }) as HTMLButtonElement).disabled, true);
  } finally { cleanup(); }
});


test("the finished card carries its own message and a next action, and choices are described by their helper text", async () => {
  const call = async (input: { action: string }): Promise<SetupResult> => {
    if (input.action === "preview") return { ok: true, message: "Preview only", plan, ticket: "example-ticket" };
    if (input.action === "create") return { ok: true, message: "Saved disabled", record, canStart: true, checks: [] };
    if (input.action === "start") return { ok: true, message: "Background supervision started", record, canStart: false, started: true, checks: [] };
    return { ok: true, message: "Nothing set up yet" };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call} onChanged={() => {}} />);
  try {
    await ui.findByText("Nothing set up yet");
    for (const name of ["Keep this conversation going", "Write my own task", "Record a goal for this task"]) {
      const input = ui.getByRole(name === "Record a goal for this task" ? "checkbox" : "radio", { name });
      const ids = (input.getAttribute("aria-describedby") ?? "").split(" ");
      assert.ok(ids[0] && document.getElementById(ids[0]!)?.textContent, `${name} is described by its helper text`);
    }
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" })); await ui.findByRole("button", { name: "Create setup" });
    fireEvent.click(ui.getByRole("button", { name: "Create setup" })); await ui.findByText("Saved disabled");
    assert.ok(ui.getByText("Saved disabled").closest(".card.done"), "the message is inside the finished card, not below the diagnostics");
    fireEvent.click(ui.getByRole("button", { name: "Start background supervision" })); await ui.findByText("Supervision started");
    assert.ok(ui.getByText(/Next: nothing to do\. looptender now checks on its own; use Pause or Stop/));
  } finally { cleanup(); }
});

test("focus rings and error text meet the contrast the form needs in both themes", async () => {
  const { SetupStyles } = await import("./setup-style.tsx");
  const { renderToStaticMarkup } = await import("react-dom/server");
  const css = renderToStaticMarkup(<SetupStyles />);
  const lum = (hex: string) => { const c = [1, 3, 5].map(i => parseInt(hex.slice(i, i + 2), 16) / 255).map(v => v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4); return 0.2126 * c[0]! + 0.7152 * c[1]! + 0.0722 * c[2]!; };
  const ratio = (a: string, b: string) => { const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p); return (x! + 0.05) / (y! + 0.05); };
  const ring = /outline:2px solid (#[0-9a-f]{6})/.exec(css)?.[1]; assert.ok(ring, "an explicit ring colour");
  assert.ok(ratio(ring!, "#ffffff") >= 3, "light"); assert.ok(ratio(ring!, "#1b1b1d") >= 3, "dark");
  assert.ok(!/outline:2px solid Highlight/.test(css));
  assert.match(css, /\.kgs-chip\{min-height:44px !important/);
});

test("slugFromTitle, providerSlugToken, and slugFromPredecessor derive clean provider-aware slugs and enforce 64-char ceiling", async () => {
  const { providerSlugToken, slugFromTitle, slugFromPredecessor } = await import("./setup-contract.ts");
  assert.equal(slugFromTitle("Fix auth token refresh (Claude 4)", "thr_example"), "fix-auth-token-refresh");
  assert.equal(slugFromTitle("Add continuation UI · Gemini 4 Hydrogen (Medium)", "thr_example"), "add-continuation-ui");
  assert.equal(slugFromTitle("Add continuation UI · Gemini 4 Neon (High)", "thr_example"), "add-continuation-ui");
  assert.equal(slugFromTitle("New thread", "thr_example"), "bb-thr-example");
  assert.equal(slugFromTitle(null, "thr_example"), "bb-thr-example");

  assert.equal(providerSlugToken(undefined), undefined);
  assert.equal(providerSlugToken({ provider: "acp-antigravity" }), "antigravity");
  assert.equal(providerSlugToken({ provider: "claude-code", providerLabel: "Claude Code" }), "claude");
  assert.equal(providerSlugToken({ provider: "codex" }), "codex");
  assert.equal(providerSlugToken({ provider: "cursor" }), "cursor");
  assert.equal(providerSlugToken({ provider: "acp-gemini" }), "gemini");
  assert.equal(providerSlugToken({ provider: "custom", providerLabel: "Very Long Custom Provider Name" }), "very-long-custom");
  assert.equal(providerSlugToken({ provider: "---" }), undefined);

  // Backward compatibility when threadMeta is omitted or unusable.
  assert.equal(slugFromPredecessor({ loop: "example-loop" }, ["example-loop"]), "example-loop-2");
  assert.equal(slugFromPredecessor({ loop: "example-loop-2" }, ["example-loop", "example-loop-2"]), "example-loop-3");
  assert.equal(slugFromPredecessor({ loop: "bb-thr_old", displayName: "Auth Refresh Work" }, []), "auth-refresh-work-2");
  assert.equal(slugFromPredecessor({ loop: "bb-thr_old", displayName: "BB work" }, []), "bb-work-2");
  assert.equal(slugFromPredecessor({ loop: "bb-thr_old", displayName: "thr_old" }, []), "bb-thr-old-2");
  assert.equal(slugFromPredecessor({ loop: "bb-thr_old", displayName: "bb-thr-old" }, []), "bb-thr-old-2");
  assert.equal(slugFromPredecessor({ loop: "looptender-coordinator-codex" }, ["looptender-coordinator-codex"]), "looptender-coordinator-2");
  assert.equal(slugFromPredecessor({ loop: "looptender-coordinator-codex" }, ["looptender-coordinator-codex"], { provider: "---" }), "looptender-coordinator-2");

  // Provider-aware continuation slugs.
  const agMeta = { provider: "acp-antigravity", providerLabel: "Antigravity" };
  assert.equal(
    slugFromPredecessor({ loop: "looptender-coordinator-codex" }, ["looptender-coordinator-codex"], agMeta),
    "looptender-coordinator-antigravity",
  );
  assert.equal(
    slugFromPredecessor({ loop: "bb-thr_old", displayName: "looptender · COORDINATOR (Codex)" }, [], agMeta),
    "looptender-coordinator-antigravity",
  );
  assert.equal(
    slugFromPredecessor({ loop: "looptender-coordinator-claude-code" }, [], { provider: "codex" }),
    "looptender-coordinator-codex",
  );
  assert.equal(
    slugFromPredecessor({ loop: "looptender-coordinator-antigravity" }, ["looptender-coordinator-antigravity"], agMeta),
    "looptender-coordinator-antigravity-2",
  );
  assert.equal(
    slugFromPredecessor({ loop: "looptender-coordinator-antigravity" }, [], agMeta),
    "looptender-coordinator-antigravity-2",
  );
  assert.equal(
    slugFromPredecessor(
      { loop: "looptender-coordinator-antigravity-2" },
      ["looptender-coordinator-antigravity", "looptender-coordinator-antigravity-2"],
      agMeta,
    ),
    "looptender-coordinator-antigravity-3",
  );

  // Fresh-setup collision disambiguation vs uncollided fresh setup unchanged.
  assert.equal(slugFromTitle("Auth Work (Gemini 4 Neon)", "thr_example", ["other-loop"], agMeta), "auth-work");
  assert.equal(slugFromTitle("Auth Work (Gemini 4 Neon)", "thr_example", ["auth-work"], agMeta), "auth-work-antigravity");
  assert.equal(
    slugFromTitle("Auth Work (Gemini 4 Neon)", "thr_example", ["auth-work", "auth-work-antigravity"], agMeta),
    "auth-work-2",
  );
  assert.equal(slugFromTitle("Auth Work", "thr_example", ["auth-work"]), "auth-work-2");

  // 64-character slug length ceiling enforcement.
  const longStem = "word-".repeat(10) + "xy"; // 52 chars
  const longContinuation = slugFromPredecessor(
    { loop: `${longStem}-antigravity` },
    [`${longStem}-antigravity`],
    { provider: "acp-antigravity" },
  );
  assert.ok(longContinuation.length <= 64, `expected <= 64 chars, got ${longContinuation.length}`);
  assert.match(longContinuation, /^[a-z0-9][a-z0-9-]{0,63}$/);
  assert.ok(longContinuation.endsWith("-antigravity-2"));

  const longFresh = slugFromTitle("a".repeat(52), "thr_example", ["a".repeat(52)], { provider: "acp-very-long-provider-name" });
  assert.ok(longFresh.length <= 64, `expected <= 64 chars, got ${longFresh.length}`);
  assert.match(longFresh, /^[a-z0-9][a-z0-9-]{0,63}$/);
  assert.ok(longFresh.endsWith("-very-long-provid"));

  const { cleanDisplayName, displayNameFromTitle, displayNameFromPredecessor, planSchema, setupInput, slugFromDisplayName } = await import("./setup-contract.ts");
  assert.equal(cleanDisplayName("  Example · COORDINATOR\n(Antigravity)  "), "Example · COORDINATOR (Antigravity)");
  // Non-space control/bidi chars are deleted, matching Go's CleanLaneTitle/CleanDisplayName.
  assert.equal(cleanDisplayName("Foo\x07\u200eBar\tBaz\u0085\u2028Qux"), "FooBar Baz Qux");
  // 70 astral-plane code points = 140 UTF-16 code units, within 80 code points and Zod max lengths.
  const astral = "🚀".repeat(70);
  assert.equal(cleanDisplayName(astral), astral);
  assert.equal(setupInput.safeParse({ action: "preview", threadId: "thr_example", displayName: astral }).success, true);
  assert.equal(planSchema.safeParse({ ...plan, displayName: astral }).success, true);
  assert.equal(displayNameFromTitle("New thread"), undefined);
  assert.equal(displayNameFromTitle("Example · COORDINATOR (Antigravity)"), "Example · COORDINATOR (Antigravity)");
  assert.deepEqual(
    displayNameFromPredecessor({ loop: "example-coord-claude", displayName: "Example · COORDINATOR (Claude)" }, "Continue from @thread:thr_old"),
    { value: "Example · COORDINATOR (Claude)", fromTitle: false },
  );
  assert.deepEqual(
    displayNameFromPredecessor({ loop: "example-coord-claude", displayName: "Example · COORDINATOR (Claude)" }, "Example · COORDINATOR (Antigravity)"),
    { value: "Example · COORDINATOR (Antigravity)", fromTitle: true },
  );
  assert.equal(slugFromDisplayName("Example · COORDINATOR (Antigravity)", "thr_example", [], agMeta), "example-coordinator");
  assert.equal(slugFromDisplayName("Example · COORDINATOR (Antigravity)", "thr_example", ["example-coordinator"], agMeta), "example-coordinator-antigravity");
  assert.equal(slugFromDisplayName("custom-loop-slug", "thr_example", ["custom-loop-slug"], agMeta), "custom-loop-slug");
  assert.equal(slugFromDisplayName("···", "thr_example"), "");
});

test("Continue a loop mode selects a predecessor, shows readable name, derives slug, explains auto-archive, and sends succeeds", async () => {
  const seen: Array<Record<string, unknown>> = [];
  const candidates = [
    { configPath: "/private/auth-work/looptender.yaml", loop: "auth-work", displayName: "Auth Work", project: "example", sameProject: true, controlState: "paused", archived: false },
  ];
  const call = async (input: Record<string, unknown>): Promise<SetupResult> => {
    seen.push(input);
    if (input.action === "inspect") return { ok: true, message: "No loop yet", threadTitle: "Continue auth work (Codex)", continuationCandidates: candidates };
    if (input.action === "preview") return { ok: true, message: "Preview only", ticket: "t1", plan: { ...plan, loop: "auth-work-2", displayName: "Continue auth work (Codex)", succeeds: { configPath: candidates[0]!.configPath, loop: "auth-work", displayName: "Auth Work" } } };
    if (input.action === "create") return { ok: true, message: "Saved disabled", record: { ...record, loop: "auth-work-2" }, canStart: true, checks: [], warnings: ["init: warning: fictional notice"] };
    return { ok: true, message: "No loop yet" };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call as never} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop yet");
    const nameInput = ui.getByLabelText("Loop name") as HTMLInputElement;
    assert.equal(nameInput.value, "Continue auth work (Codex)");
    assert.ok(ui.getByText((_, el) => el?.tagName === "SPAN" && el.textContent === "Loop ID (slug): continue-auth-work"));
    fireEvent.click(ui.getByRole("tab", { name: /Continue existing/ }));
    assert.ok(ui.getByText(/archived automatically once this new loop completes its first check; nothing is deleted/));
    fireEvent.change(ui.getByLabelText("Loop to continue"), { target: { value: candidates[0]!.configPath } });
    assert.equal(nameInput.value, "Continue auth work (Codex)");
    assert.ok(ui.getByText((_, el) => el?.tagName === "SPAN" && el.textContent === "Loop ID (slug): auth-work-2"));
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByText(/Auth Work \(auth-work\) — archived automatically after first completed check/);
    assert.ok(ui.getByText(/a deadline or send limit reached there is not inherited/));
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByText("init: warning: fictional notice");
    const createCall = seen.find(c => c.action === "create")!;
    assert.equal(createCall.succeeds, candidates[0]!.configPath);
    assert.equal(createCall.name, "auth-work-2");
    assert.equal(createCall.displayName, "Continue auth work (Codex)");
    // The app form's cooperative marker: on the preview, and bound to the ticket on create.
    assert.deepEqual(seen.find(c => c.action === "preview")!.appForm, { form: "continue" });
    assert.deepEqual(createCall.appForm, { form: "continue", ticket: "t1" });
  } finally { cleanup(); }
});

test("SetupPanel prefills readable display names and derives provider-aware continuation and collided fresh-setup slugs while keeping Loop name editable", async () => {
  const seen: Array<Record<string, unknown>> = [];
  const meta = { provider: "acp-antigravity", providerLabel: "Antigravity", model: "gemini-4-neon", modelLabel: "Gemini 4 Neon", reasoningLevel: "high" };
  const candidates = [
    { configPath: "/private/looptender-coordinator-codex/looptender.yaml", loop: "looptender-coordinator-codex", displayName: "looptender · COORDINATOR (Codex)", project: "example", sameProject: true, controlState: "paused", archived: false },
    { configPath: "/private/bb-thr_old/looptender.yaml", loop: "bb-thr_old", displayName: "looptender · COORDINATOR (Codex)", project: "example", sameProject: true, controlState: "paused", archived: false },
    { configPath: "/private/coordinator-work/looptender.yaml", loop: "coordinator-work", displayName: "Coordinator Work", project: "example", sameProject: true, controlState: "running", archived: false },
  ];
  const call = async (input: Record<string, unknown>): Promise<SetupResult> => {
    seen.push(input);
    if (input.action === "inspect") {
      return { ok: true, message: "No loop yet", threadTitle: "Coordinator Work · Gemini 4 Neon (High)", threadMeta: meta, continuationCandidates: candidates };
    }
    return { ok: true, message: "Preview only", ticket: "t1", plan: { ...plan, loop: String(input.name ?? plan.loop), ...(input.displayName ? { displayName: String(input.displayName) } : {}), provider: meta.provider } };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call as never} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop yet");
    const nameInput = ui.getByLabelText("Loop name") as HTMLInputElement;
    // Prefills the readable thread title while deriving the collided provider-aware slug.
    assert.equal(nameInput.value, "Coordinator Work · Gemini 4 Neon (High)");
    assert.ok(ui.getByText((_, el) => el?.tagName === "SPAN" && el.textContent === "Loop ID (slug): coordinator-work-antigravity"));

    // Switching to Continue existing and selecting predecessors derives provider-aware continuation slug.
    fireEvent.click(ui.getByRole("tab", { name: /Continue existing/ }));
    fireEvent.change(ui.getByLabelText("Loop to continue"), { target: { value: candidates[0]!.configPath } });
    assert.ok(ui.getByText((_, el) => el?.tagName === "SPAN" && el.textContent === "Loop ID (slug): looptender-coordinator-antigravity"));
    fireEvent.change(ui.getByLabelText("Loop to continue"), { target: { value: candidates[1]!.configPath } });
    assert.ok(ui.getByText((_, el) => el?.tagName === "SPAN" && el.textContent === "Loop ID (slug): looptender-coordinator-antigravity"));

    // Switching back to New loop restores fresh title & slug; manual edit (human name or raw slug) is preserved across switches.
    fireEvent.click(ui.getByRole("tab", { name: "New loop" }));
    assert.equal(nameInput.value, "Coordinator Work · Gemini 4 Neon (High)");
    assert.ok(ui.getByText((_, el) => el?.tagName === "SPAN" && el.textContent === "Loop ID (slug): coordinator-work-antigravity"));
    fireEvent.change(nameInput, { target: { value: "custom-loop-slug" } });
    assert.equal(nameInput.value, "custom-loop-slug");
    fireEvent.click(ui.getByRole("tab", { name: /Continue existing/ }));
    assert.equal(nameInput.value, "custom-loop-slug");
    // Raw slug typed directly sends name without redundant displayName.
    fireEvent.click(ui.getByRole("tab", { name: "New loop" }));
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    const preview = seen.filter(i => i.action === "preview").at(-1)!;
    assert.equal(preview.name, "custom-loop-slug");
    assert.equal(preview.displayName, undefined);
  } finally { cleanup(); }
});

test("displays current provider and model for non-Claude threads without defaulting to Claude/Fable/Opus, and keeps modal compact with collapsed accordions", async () => {
  const meta = { provider: "acp-antigravity", providerLabel: "Antigravity", model: "gemini-4-neon", modelLabel: "Gemini 4 Neon", reasoningLevel: "high" };
  const agPlan = { ...plan, provider: "acp-antigravity" };
  const agRecord = { ...record, provider: "acp-antigravity" };
  const call = async (input: { action: string }): Promise<SetupResult> => {
    if (input.action === "preview") return { ok: true, message: "Preview without takeover", plan: agPlan, threadMeta: meta, ticket: "ag-ticket", task: "Keep going" };
    if (input.action === "create") return { ok: true, message: "Saved disabled", record: agRecord, canStart: true, checks: [{ id: "agent.primary.target", status: "ok", message: "Verified" }], threadMeta: meta };
    return { ok: true, message: "No loop yet", threadMeta: meta };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call} onChanged={() => {}} />);
  try {
    await ui.findByText(/Running on Antigravity · Gemini 4 Neon \(high\)/);
    assert.equal(/claude|fable|opus/i.test(ui.container.textContent ?? ""), false);
    const details = [...ui.container.querySelectorAll("details")] as HTMLDetailsElement[];
    assert.ok(details.length >= 1 && details.every(d => !d.open), "secondary Options accordion starts collapsed");

    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    assert.equal(/claude|fable|opus/i.test(ui.container.textContent ?? ""), false);
    assert.ok(ui.getAllByText(/Antigravity · Gemini 4 Neon \(high\)/).length >= 2);
    const previewDetails = [...ui.container.querySelectorAll("details")] as HTMLDetailsElement[];
    assert.ok(previewDetails.length >= 2 && previewDetails.every(d => !d.open), "preview path/task/limit details start collapsed");

    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByRole("button", { name: "Start background supervision" });
    assert.equal(/claude|fable|opus/i.test(ui.container.textContent ?? ""), false);
    const doneDetails = [...ui.container.querySelectorAll("details")] as HTMLDetailsElement[];
    assert.ok(doneDetails.every(d => !d.open), "saved config path and diagnostics start collapsed");
  } finally { cleanup(); }
});

test("modal styles bound height, tighten spacing, and avoid left-accent borders", async () => {
  const { SetupStyles } = await import("./setup-style.tsx");
  const { renderToStaticMarkup } = await import("react-dom/server");
  const css = renderToStaticMarkup(<SetupStyles />);
  assert.match(css, /max-height:min\(76vh,620px\)/);
  assert.match(css, /overflow-y:auto/);
  assert.match(css, /min-height:68px/);
  assert.equal(/border-left/i.test(css), false);
});

test("Minimize button works on form, preview, saved, and started states; Supervision started is compact with Done and collapsed Details & diagnostics", async () => {
  let closes = 0;
  const meta = { provider: "acp-antigravity", providerLabel: "Antigravity", model: "gemini-4-neon", modelLabel: "Gemini 4 Neon", reasoningLevel: "high" };
  const call = async (input: { action: string }): Promise<SetupResult> => {
    if (input.action === "preview") return { ok: true, message: "Preview only", plan, ticket: "example-ticket", threadMeta: meta };
    if (input.action === "create") return { ok: true, message: "Saved disabled", record, canStart: true, checks: [{ id: "c1", status: "ok", message: "Verified" }], threadMeta: meta };
    if (input.action === "start") return { ok: true, message: "Background supervision started (user service installed; survives reboot). Existing timers were not changed.", record, canStart: false, started: true, checks: [{ id: "c1", status: "ok", message: "Verified" }], threadMeta: meta };
    return { ok: true, message: "Nothing set up yet", threadMeta: meta };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call} onChanged={() => {}} onClose={() => closes++} />);
  try {
    await ui.findByText("Nothing set up yet");
    // New vs Continue helper copy clearly distinguishes native BB continuation vs takeover.
    assert.ok(ui.getByText(/For a brand-new goal on this thread\. \(If you're continuing an existing supervised BB thread directly, it's already covered\.\)/));
    assert.ok(ui.getByText(/You opened a new BB thread to take over an older loop's goal/));

    // Form state has Minimize.
    fireEvent.click(ui.getByRole("button", { name: "Minimize Add to Looptender" }));
    assert.equal(closes, 1);

    // Preview state has Minimize.
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    fireEvent.click(ui.getByRole("button", { name: "Minimize Add to Looptender" }));
    assert.equal(closes, 2);

    // Saved state has Minimize.
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByText("Setup created, switched off");
    fireEvent.click(ui.getByRole("button", { name: "Minimize Add to Looptender" }));
    assert.equal(closes, 3);

    // Started state shows crisp 3-line summary, prominent Done button, collapsed Details & diagnostics, and Minimize.
    fireEvent.click(ui.getByRole("button", { name: "Start background supervision" }));
    await ui.findByText("Supervision started");
    assert.ok(ui.getByText("user service installed"));
    assert.ok(ui.getByText("Antigravity · Gemini 4 Neon (high)"));
    assert.deepEqual(primaries(ui), ["Done"]);
    const accordions = [...ui.container.querySelectorAll("details")] as HTMLDetailsElement[];
    assert.equal(accordions.length, 1);
    assert.equal(accordions[0]!.open, false);
    assert.equal(accordions[0]!.querySelector("summary")?.textContent, "Details & diagnostics (1)");

    fireEvent.click(ui.getByRole("button", { name: "Minimize Add to Looptender" }));
    assert.equal(closes, 4);
    fireEvent.click(ui.getByRole("button", { name: "Done" }));
    assert.equal(closes, 5);
  } finally { cleanup(); }
});

test("setup mode tablist supports ArrowLeft/ArrowRight switching, roving tabIndex, ARIA tabpanel linkage, and unique IDs across instances", async () => {
  const call = async (): Promise<SetupResult> => ({ ok: true, message: "Nothing set up yet" });
  const ui = render(<>
    <SetupPanel threadId="thr_example" call={call} onChanged={() => {}} />
    <SetupPanel threadId="thr_example" call={call} onChanged={() => {}} />
  </>);
  try {
    await ui.findAllByText("Nothing set up yet");
    const newTabs = ui.getAllByRole("tab", { name: "New loop" }) as HTMLButtonElement[];
    const continueTabs = ui.getAllByRole("tab", { name: /Continue existing/ }) as HTMLButtonElement[];
    const tabpanels = ui.getAllByRole("tabpanel");
    const newTab = newTabs[0]!;
    const continueTab = continueTabs[0]!;
    const tabpanel = tabpanels[0]!;

    assert.notEqual(newTabs[0]!.id, newTabs[1]!.id);
    assert.notEqual(continueTabs[0]!.id, continueTabs[1]!.id);
    assert.notEqual(tabpanels[0]!.id, tabpanels[1]!.id);

    assert.equal(newTab.getAttribute("aria-selected"), "true");
    assert.equal(newTab.tabIndex, 0);
    assert.equal(continueTab.getAttribute("aria-selected"), "false");
    assert.equal(continueTab.tabIndex, -1);
    assert.equal(newTab.getAttribute("aria-controls"), tabpanel.id);
    assert.equal(continueTab.getAttribute("aria-controls"), tabpanel.id);
    assert.equal(tabpanel.getAttribute("aria-labelledby"), newTab.id);

    newTab.focus();
    fireEvent.keyDown(newTab, { key: "ArrowRight" });
    assert.equal(continueTab.getAttribute("aria-selected"), "true");
    assert.equal(continueTab.tabIndex, 0);
    assert.equal(newTab.tabIndex, -1);
    assert.equal(document.activeElement, continueTab);
    assert.equal(tabpanel.getAttribute("aria-labelledby"), continueTab.id);
    assert.ok(ui.getByText("No existing loops found on this host."));

    fireEvent.keyDown(continueTab, { key: "ArrowLeft" });
    assert.equal(newTab.getAttribute("aria-selected"), "true");
    assert.equal(newTab.tabIndex, 0);
    assert.equal(continueTab.tabIndex, -1);
    assert.equal(document.activeElement, newTab);
    assert.equal(tabpanel.getAttribute("aria-labelledby"), newTab.id);
  } finally { cleanup(); }
});

test("Refresh diagnostics on Supervision started view preserves user service label and exits when inspect reports canStart", async () => {
  let inspectCount = 0;
  const call = async (input: { action: string }): Promise<SetupResult> => {
    if (input.action === "preview") return { ok: true, message: "Preview only", plan, ticket: "example-ticket" };
    if (input.action === "create") return { ok: true, message: "Saved disabled", record, canStart: true, checks: [{ id: "c1", status: "ok", message: "Initial" }] };
    if (input.action === "start") return { ok: true, message: "Background supervision started (user service installed; survives reboot).", record, canStart: false, started: true, checks: [{ id: "c1", status: "ok", message: "Initial" }] };
    if (input.action === "inspect") {
      inspectCount++;
      if (inspectCount === 1) return { ok: true, message: "Nothing set up yet" };
      if (inspectCount === 2) return { ok: true, message: "Refreshed", record, canStart: false, checks: [{ id: "c2", status: "ok", message: "Refreshed check" }] };
      return { ok: true, message: "Saved disabled again", record, canStart: true, checks: [{ id: "c3", status: "ok", message: "Stopped externally" }] };
    }
    return { ok: true, message: "Nothing set up yet" };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call} onChanged={() => {}} />);
  try {
    await ui.findByText("Nothing set up yet");
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByRole("button", { name: "Start background supervision" });
    fireEvent.click(ui.getByRole("button", { name: "Start background supervision" }));
    await ui.findByText("Supervision started");
    assert.ok(ui.getByText("user service installed"));

    // First refresh still running (canStart: false): stays on Supervision started and preserves "user service installed".
    fireEvent.click(ui.getByRole("button", { name: "Refresh diagnostics" }));
    await ui.findByText("ok: Refreshed check");
    assert.ok(ui.getByText("Supervision started"));
    assert.ok(ui.getByText("user service installed"));
    assert.equal(ui.queryByRole("button", { name: "Start background supervision" }), null);

    // Second refresh reports canStart: true (e.g. stopped externally): exits Supervision started so Start is shown again.
    fireEvent.click(ui.getByRole("button", { name: "Refresh diagnostics" }));
    await ui.findByRole("button", { name: "Start background supervision" });
    assert.equal(ui.queryByText("Supervision started"), null);
    assert.ok(ui.getByText("ok: Stopped externally"));
  } finally { cleanup(); }
});

test("large pasted tasks remain whole, use UTF-8 bytes, and recover after validation and RPC failures", async () => {
  const sent: string[] = [];
  const ui = render(<SetupPanel threadId="thr_example" onChanged={() => {}} call={async input => {
    if (input.action === "preview") { sent.push(input.task!); throw new Error("fictional RPC refusal"); }
    return { ok: true, conversation: "none", message: "Write a fictional task." };
  }} />);
  try {
    await ui.findByText("Write a fictional task.");
    const field = ui.getByLabelText("Task and completion criteria") as HTMLTextAreaElement;
    // jsdom does not enforce browser paste maxlength: check the native
    // constraint explicitly as well as exercising the controlled input.
    assert.equal(field.hasAttribute("maxlength"), false, "native paste must not discard the tail");
    const paste = (value: string) => {
      fireEvent.paste(field, { clipboardData: { getData: () => value } });
      fireEvent.change(field, { target: { value } });
      assert.equal(field.value, value);
    };
    const ascii = "a".repeat(300 * 1024) + " end of fictional task";
    paste(ascii);
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await waitFor(() => assert.equal(sent.length, 1));
    await ui.findByRole("alert");
    assert.equal(sent[0], ascii); assert.equal(field.value, ascii);
    const oversized = "界".repeat(400_000);
    paste(oversized);
    assert.match(ui.container.textContent!, /1200000.*1048576.*UTF-8 bytes/);
    assert.equal(field.getAttribute("aria-invalid"), "true");
    assert.equal((ui.getByRole("button", { name: "Preview setup" }) as HTMLButtonElement).disabled, true);
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    assert.equal(sent.length, 1); assert.equal(field.value, oversized);
    const exact = "🙂".repeat(262144);
    paste(exact);
    assert.match(ui.container.textContent!, /1048576.*1048576.*UTF-8 bytes/);
    assert.equal((ui.getByRole("button", { name: "Preview setup" }) as HTMLButtonElement).disabled, false);
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await waitFor(() => assert.equal(sent.length, 2));
    await ui.findByRole("alert");
    assert.equal(sent[1], exact); assert.equal(field.value, exact);
    paste(exact + "x");
    assert.equal((ui.getByRole("button", { name: "Preview setup" }) as HTMLButtonElement).disabled, true);
    assert.equal(field.value, exact + "x");
    const whitespace = " ".repeat(1048577);
    paste(whitespace);
    assert.match(ui.getByRole("alert").textContent!, /1048576 UTF-8 bytes/);
    assert.equal(field.value, whitespace);
  } finally { cleanup(); }
});

test("a Continue preview refused because the earlier loop is held for a restricted turn shows why, and no override", async () => {
  const candidates = [
    { configPath: "/private/auth-work/looptender.yaml", loop: "auth-work", displayName: "Auth Work", project: "example", sameProject: true, controlState: "awaiting user", archived: false },
  ];
  const refused = { code: "predecessor_held" as const, otherLoop: "auth-work", successionHold: "restricted" as const };
  const message = refusalMessage(refused, "init");
  const call = async (input: Record<string, unknown>): Promise<SetupResult> => {
    if (input.action === "inspect") return { ok: true, message: "No loop yet", continuationCandidates: candidates };
    if (input.action === "preview") return { ok: false, refused, message };
    return { ok: true, message: "No loop yet" };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call as never} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop yet");
    fireEvent.click(ui.getByRole("tab", { name: /Continue existing/ }));
    fireEvent.change(ui.getByLabelText("Loop to continue"), { target: { value: candidates[0]!.configPath } });
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    const alert = await ui.findByRole("alert");
    assert.equal(alert.textContent, message);
    assert.match(message, /restricted turn/);
    assert.match(message, /Resolve it on loop auth-work/);
    assert.match(message, /it is not offered here/);
    assert.equal(ui.queryByRole("button", { name: /Create|Start|anyway|override|accept/i }), null);
    assert.equal(ui.queryByRole("checkbox", { name: /accept|override/i }), null);
  } finally { ui.unmount(); cleanup(); }
});

test("the decisions record is off by default, needs an absolute path, and is sent only when chosen", async () => {
  const inputs: Record<string, unknown>[] = [];
  const call = async (input: Record<string, unknown>): Promise<SetupResult> => {
    inputs.push(input);
    const choice = input.decisionsRecord as { path: string; create: boolean } | undefined;
    if (input.action === "preview") return { ok: true, message: "Preview only", plan: { ...plan, ...(choice ? { decisionsRecord: { path: choice.path, source: choice.create ? "created" as const : "named" as const } } : {}) }, ticket: "example-ticket" };
    return { ok: true, message: "Nothing set up yet" };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call as never} onChanged={() => {}} />);
  try {
    await ui.findByText("Nothing set up yet");
    const box = ui.getByLabelText("Use a decisions record file") as HTMLInputElement;
    assert.equal(box.checked, false);
    assert.equal(ui.queryByLabelText("Decisions record file"), null);
    assert.equal(ui.queryByLabelText("Carry over the decisions record"), null, "only when continuing");
    fireEvent.click(box);
    const field = ui.getByLabelText("Decisions record file") as HTMLInputElement;
    assert.equal((ui.getByLabelText("Create it as a new empty file") as HTMLInputElement).checked, true);
    fireEvent.change(field, { target: { value: "relative.md" } });
    assert.equal((ui.getByRole("button", { name: "Preview setup" }) as HTMLButtonElement).disabled, true);
    fireEvent.change(field, { target: { value: "/private/example/decisions/release-prep.md" } });
    fireEvent.click(ui.getByLabelText("Create it as a new empty file"));
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    assert.deepEqual(inputs.find(i => i.action === "preview")?.decisionsRecord, { path: "/private/example/decisions/release-prep.md", create: false });
    assert.ok(ui.getByText(/release-prep\.md — named; looptender never opens it/));
  } finally { cleanup(); }
});

test("continuing a loop, its decisions record is carried over unless declined, and another file replaces it", async () => {
  const seen: Array<Record<string, unknown>> = [];
  const candidates = [
    { configPath: "/private/auth-work/looptender.yaml", loop: "auth-work", displayName: "Auth Work", project: "example", sameProject: true, controlState: "paused", archived: false },
  ];
  const call = async (input: Record<string, unknown>): Promise<SetupResult> => {
    seen.push(input);
    if (input.action === "inspect") return { ok: true, message: "No loop yet", continuationCandidates: candidates };
    if (input.action === "preview") return { ok: true, message: "Preview only", ticket: "t1", plan: { ...plan, loop: "auth-work-2", succeeds: { configPath: candidates[0]!.configPath, loop: "auth-work" } } };
    return { ok: true, message: "No loop yet" };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call as never} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop yet");
    fireEvent.click(ui.getByRole("tab", { name: /Continue existing/ }));
    fireEvent.change(ui.getByLabelText("Loop to continue"), { target: { value: candidates[0]!.configPath } });
    const carry = ui.getByLabelText("Carry over the decisions record") as HTMLInputElement;
    assert.equal(carry.checked, true);
    // Carried over: nothing is sent, and the CLI carries it.
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    assert.equal(seen.filter(c => c.action === "preview").at(-1)?.decisionsRecord, undefined);
    // Declined: sent as decline.
    fireEvent.click(carry);
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    assert.equal(seen.filter(c => c.action === "preview").at(-1)?.decisionsRecord, "decline");
    // Another file replaces it, and the carry-over choice is set aside.
    assert.ok(ui.getByText("Use another decisions record file"));
    fireEvent.click(ui.getByLabelText("Use a decisions record file"));
    assert.equal((ui.getByLabelText("Carry over the decisions record") as HTMLInputElement).disabled, true);
    fireEvent.change(ui.getByLabelText("Decisions record file"), { target: { value: "/private/example/decisions/auth.md" } });
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    assert.deepEqual(seen.filter(c => c.action === "preview").at(-1)?.decisionsRecord, { path: "/private/example/decisions/auth.md", create: true });
  } finally { cleanup(); }
});

test("the Continue form shows the guard's reason for every hold code, and an unknown one, with no override", async () => {
  const candidates = [
    { configPath: "/private/auth-work/looptender.yaml", loop: "auth-work", displayName: "Auth Work", project: "example", sameProject: true, controlState: "awaiting user", archived: false },
  ];
  for (const hold of [...guardHoldCodes, "example_future_hold"]) {
    const refused = { code: "predecessor_held" as const, otherLoop: "auth-work", successionHold: hold };
    const message = refusalMessage(refused, "init");
    const call = async (input: Record<string, unknown>): Promise<SetupResult> => {
      if (input.action === "inspect") return { ok: true, message: "No loop yet", continuationCandidates: candidates };
      if (input.action === "preview") return { ok: false, refused, message };
      return { ok: true, message: "No loop yet" };
    };
    const ui = render(<SetupPanel threadId="thr_example" call={call as never} onChanged={() => {}} />);
    try {
      await ui.findByText("No loop yet");
      fireEvent.click(ui.getByRole("tab", { name: /Continue existing/ }));
      fireEvent.change(ui.getByLabelText("Loop to continue"), { target: { value: candidates[0]!.configPath } });
      fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
      const alert = await ui.findByRole("alert");
      assert.equal(alert.textContent, message, hold);
      assert.equal(ui.queryByRole("button", { name: /Create|Start|anyway|override|accept/i }), null, hold);
      assert.equal(ui.queryByRole("checkbox", { name: /accept|override/i }), null, hold);
    } finally { ui.unmount(); cleanup(); }
  }
});
