import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, realpath, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { JSDOM } from "jsdom";
import { setupOnHost, type Execute } from "./setup-host.ts";
import { fixture } from "./setup-controller.test.ts";
import type { SetupResult } from "./setup-contract.ts";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://example.com" });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, IS_REACT_ACT_ENVIRONMENT: true });
Object.defineProperty(globalThis, "navigator", { value: dom.window.navigator, configurable: true });
const { render, fireEvent, cleanup } = await import("@testing-library/react");
const { SetupPanel, idleSpacingReview, IDLE_SPACING_HELP_ON, IDLE_SPACING_HELP_OFF } = await import("./setup-panel.tsx");
const { NEW_THREAD_IDLE_SPACING } = await import("./new-thread-control.tsx");

const WRITTEN = { written: true, first: "10m0s", max: "50m0s" };
const DECLINED = { written: false, reason: "declined" };

// A fake looptender: the reply init gives for a BB thread, with what it did
// about idle spacing as the real CLI reports it (its sentence included).
async function hostCase(body: (c: { root: string; input: Parameters<typeof setupOnHost>[0]; reply: (idle?: unknown) => Record<string, unknown> }) => Promise<void>) {
  const root = await realpath(await mkdtemp(join(tmpdir(), "looptender-plugin-")));
  try {
    const target = { threadId: "thr_example", environmentId: "env_example", projectId: "proj_example", hostId: "host_example", project: root, provider: "codex" };
    const input = { bin: "looptender", target, name: "example-loop", task: "Fictional private task", dryRun: true };
    const reply = (idle?: unknown) => ({ schemaVersion: 1, outcome: "preview", loop: input.name, project: root, configPath: join(root, "outside", "looptender.yaml"), stateDir: join(root, "outside", "state"),
      primary: { agent: { adapter: "bb", bbThread: target.threadId, provider: target.provider } }, fallbacks: [],
      limits: { interval: "5m0s", wakeEvery: "1h0m0s", stallAfter: "30m0s", backoff: "10m0s", maxNudges: 3, maxReprompts: 3, failoverOn: [] },
      ...(idle === undefined ? {} : { idleSpacing: idle }) });
    await body({ root, input, reply });
  } finally { await rm(root, { recursive: true, force: true }); }
}
function planOf(r: Awaited<ReturnType<typeof setupOnHost>>) {
  assert.ok("plan" in r, `no plan: ${JSON.stringify(r)}`);
  return r.plan;
}

test("by default init is asked for nothing extra and the plan carries the idle spacing it reported", async () => {
  await hostCase(async ({ input, reply }) => {
    const run: Execute = async (_bin, args) => {
      assert.ok(!args.includes("--no-idle-spacing"));
      return { code: 0, data: reply({ ...WRITTEN, text: "Idle wakes: a sentence for a terminal that names --no-idle-spacing" }) };
    };
    const plan = planOf(await setupOnHost(input, undefined, run));
    // The waits come through; the CLI's own sentence does not.
    assert.deepEqual(plan.idleSpacing, WRITTEN);
  });
});

test("turned off, init gets --no-idle-spacing and must not report the key written", async () => {
  await hostCase(async ({ input, reply }) => {
    let answer: unknown = { ...DECLINED, text: "Idle wakes: not spaced" };
    const run: Execute = async (_bin, args) => {
      assert.deepEqual(args.slice(-2), ["--no-idle-spacing", "--dry-run"]);
      return { code: 0, data: reply(answer) };
    };
    assert.deepEqual(planOf(await setupOnHost({ ...input, noIdleSpacing: true }, undefined, run)).idleSpacing, DECLINED);
    answer = WRITTEN;
    await assert.rejects(setupOnHost({ ...input, noIdleSpacing: true }, undefined, run), /idle spacing that was turned off/);
  });
});

test("a looptender from before the flag is asked again without it, and its plan has no idle spacing", async () => {
  await hostCase(async ({ input, reply }) => {
    const seen: string[][] = [];
    const run: Execute = async (_bin, args) => {
      seen.push(args);
      // An unknown flag: a usage error with nothing printed.
      if (args.includes("--no-idle-spacing")) return { code: 2, data: null, emptyStdout: true };
      return { code: 0, data: reply() };
    };
    const plan = planOf(await setupOnHost({ ...input, noIdleSpacing: true }, undefined, run));
    assert.equal(plan.idleSpacing, undefined);
    assert.equal(seen.length, 2); assert.ok(!seen[1].includes("--no-idle-spacing")); assert.ok(seen[1].includes("--dry-run"));
    // Left on, such a looptender is asked once, and still reports none.
    seen.length = 0;
    assert.equal(planOf(await setupOnHost(input, undefined, run)).idleSpacing, undefined);
    assert.equal(seen.length, 1);
  });
});

test("a key left out for a reason comes through with the reason, and a malformed report fails closed", async () => {
  await hostCase(async ({ input, reply }) => {
    let answer: unknown = { written: false, reason: "observed_session" };
    const run: Execute = async () => ({ code: 0, data: reply(answer) });
    assert.deepEqual(planOf(await setupOnHost(input, undefined, run)).idleSpacing, { written: false, reason: "observed_session" });
    for (const bad of [{ written: "yes" }, { first: "10m0s" }, "on", { written: true, first: "x".repeat(40) }]) {
      answer = bad;
      const r = await setupOnHost(input, undefined, run).catch(() => ({ failed: true }));
      assert.ok("failed" in r, `accepted ${JSON.stringify(bad)}`);
    }
  });
});

test("the choice made at preview reaches every init and cannot change at creation", async () => {
  const f = fixture();
  const seen: (boolean | undefined)[] = [];
  const init = f.d.init;
  f.d.init = async (bin, target, name, task, dry, goal, bounds, follow, takeover, succeeds, noIdleSpacing) => {
    seen.push(noIdleSpacing);
    const r = await init(bin, target, name, task, dry, goal, bounds, follow, takeover, succeeds);
    return "plan" in r ? { plan: { ...r.plan, idleSpacing: noIdleSpacing ? DECLINED : WRITTEN } } : r;
  };
  const call = (action: "preview" | "create", idleSpacing?: "on" | "off", ticket?: string) =>
    f.controller.call({ action, threadId: "thr_example", name: "example-loop", task: "Fictional private task", ticket, ...(idleSpacing ? { idleSpacing } : {}) });
  // Left alone, and "on": written, and never the flag.
  for (const choice of [undefined, "on"] as const) {
    seen.length = 0;
    const p = await call("preview", choice);
    assert.equal(p.ok, true); assert.deepEqual(p.plan?.idleSpacing, WRITTEN);
    assert.equal((await call("create", choice, p.ticket)).ok, true);
    assert.ok(seen.length >= 3 && seen.every(v => v === false), JSON.stringify(seen));
    await f.d.save([]);
  }
  // Off: the flag on the preview, the re-check and the creation.
  seen.length = 0;
  const off = await call("preview", "off");
  assert.equal(off.ok, true); assert.deepEqual(off.plan?.idleSpacing, DECLINED);
  assert.equal((await call("create", "off", off.ticket)).ok, true);
  assert.ok(seen.length >= 3 && seen.every(v => v === true), JSON.stringify(seen));
  await f.d.save([]);
  // A preview with it off is not created with it on, nor the other way round.
  for (const [previewed, created] of [["off", "on"], ["on", "off"], ["off", undefined]] as const) {
    const p = await call("preview", previewed);
    const r = await call("create", created, p.ticket);
    assert.equal(r.ok, false); assert.match(r.message ?? "", /Preview again/);
    assert.equal(f.records().length, 0);
  }
  // A looptender that writes the key although it was turned off is not trusted.
  f.d.init = async (bin, target, name, task, dry, goal, bounds, follow, takeover, succeeds) => {
    const r = await init(bin, target, name, task, dry, goal, bounds, follow, takeover, succeeds);
    return "plan" in r ? { plan: { ...r.plan, idleSpacing: WRITTEN } } : r;
  };
  const untrusted = await call("preview", "off");
  assert.equal(untrusted.ok, false); assert.match(untrusted.message ?? "", /idle spacing that was turned off/); assert.equal(untrusted.ticket, undefined);
});

test("the review line says what will be written, or why not, in fixed words", () => {
  assert.equal(idleSpacingReview(WRITTEN),
    'Spaced when the last wake changed nothing: the next waits 10m0s, doubling to 50m0s at most (progress.idle_spacing, no hold). The cap sits under an assumed one-hour prompt-cache lifetime; the saving is unmeasured. Clear "Space idle wakes that change nothing" to leave it out.');
  assert.equal(idleSpacingReview(DECLINED), "Not written, as chosen: an idle thread is woken at every check.");
  assert.equal(idleSpacingReview({ written: false, reason: "observed_session" }), "Not written: looptender only observes this session and sends it nothing, so there is no idle wake to space.");
  assert.equal(idleSpacingReview({ written: false, reason: "something-new" }), "Not written.");
  assert.equal(idleSpacingReview({ written: false }), "Not written.");
  assert.equal(idleSpacingReview(undefined), "Not written: this looptender does not set up idle spacing. An idle thread is woken at every check.");
  // The New thread banner creates the setup on send: it must not suggest a
  // choice it does not offer, and must say how to end up without the key.
  assert.match(NEW_THREAD_IDLE_SPACING, /there is no switch for it here/);
  assert.match(NEW_THREAD_IDLE_SPACING, /turn this off, send the thread as a normal thread, then open Add to Looptender on that thread and clear the option/);
  assert.doesNotMatch(NEW_THREAD_IDLE_SPACING, /add the thread from its own/);
  for (const said of [IDLE_SPACING_HELP_ON, NEW_THREAD_IDLE_SPACING]) {
    assert.match(said, /50 minutes at most/); assert.match(said, /assumed one-hour prompt-cache lifetime/); assert.match(said, /the saving is unmeasured/);
  }
});

test("the form offers the option on, shows the line before Create, and clearing it asks for it off", async () => {
  const base = { loop: "example-loop", project: "/projects/example", configPath: "/private/example-loop/looptender.yaml", stateDir: "/private/example-loop/state", threadId: "thr_example", provider: "codex",
    limits: { interval: "5m", wakeEvery: "1h", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3 } };
  const inputs: Record<string, unknown>[] = [];
  const call = async (input: { action: string }): Promise<SetupResult> => {
    inputs.push(input as Record<string, unknown>);
    const off = (input as { idleSpacing?: string }).idleSpacing === "off";
    if (input.action === "preview") return { ok: true, message: "Preview only", plan: { ...base, idleSpacing: off ? DECLINED : WRITTEN }, ticket: off ? "ticket-off" : "ticket-on" };
    if (input.action === "create") return { ok: true, message: "Saved disabled", record: { id: "example-record", loop: base.loop, configPath: base.configPath, threadId: base.threadId, project: base.project, provider: base.provider, environmentId: "env_example", projectId: "proj_example", hostId: "host_example" }, canStart: true, checks: [] };
    return { ok: true, message: "No loop is set up for this thread yet." };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop is set up for this thread yet.");
    const box = ui.getByRole("checkbox", { name: "Space idle wakes that change nothing" }) as HTMLInputElement;
    assert.equal(box.checked, true);
    assert.ok(ui.getByText(IDLE_SPACING_HELP_ON));
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    // Shown before Create, with nothing created yet.
    assert.equal(ui.getByLabelText("Idle wakes").textContent, idleSpacingReview(WRITTEN));
    assert.ok(!inputs.some(i => i.action === "create"));
    assert.equal(inputs.filter(i => i.action === "preview").at(-1)?.idleSpacing, undefined);
    // Clearing it invalidates the preview; the next one asks for it off.
    fireEvent.click(box);
    assert.equal(ui.queryByRole("button", { name: "Create setup" }), null);
    assert.ok(ui.getByText(IDLE_SPACING_HELP_OFF));
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    await ui.findByRole("button", { name: "Create setup" });
    assert.equal(inputs.filter(i => i.action === "preview").at(-1)?.idleSpacing, "off");
    assert.equal(ui.getByLabelText("Idle wakes").textContent, idleSpacingReview(DECLINED));
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByText("Saved disabled");
    const created = inputs.find(i => i.action === "create");
    assert.equal(created?.idleSpacing, "off"); assert.equal(created?.ticket, "ticket-off");
  } finally { cleanup(); }
});
