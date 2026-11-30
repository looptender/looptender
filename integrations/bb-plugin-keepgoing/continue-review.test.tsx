import { test } from "node:test";
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import type { SetupResult } from "./setup-contract.ts";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://example.com" });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, IS_REACT_ACT_ENVIRONMENT: true });
Object.defineProperty(globalThis, "navigator", { value: dom.window.navigator, configurable: true });
const { render, fireEvent, cleanup } = await import("@testing-library/react");
const { SetupPanel } = await import("./setup-panel.tsx");

const PRED = "/private/example-coordinator/looptender.yaml";
const plan = { loop: "example-coordinator-2", project: "/projects/new-example", configPath: "/private/example-loop/looptender.yaml", stateDir: "/private/example-loop/state", threadId: "thr_example", provider: "codex", limits: { interval: "5m", wakeEvery: "1h", stallAfter: "30m", backoff: "10m", maxNudges: 3, maxReprompts: 3 } };
const candidates = [{ configPath: PRED, loop: "example-coordinator", displayName: "Example Coordinator", sameProject: false, controlState: "awaiting user", archived: false }];

// The review shows the repositories the new loop will track, pre-filled from
// the earlier loop and editable, with a line for one outside this thread's
// checkout; an edit is used only after previewing again, and create sends
// exactly the previewed list.
test("Continue existing reviews the repositories to track, says what Create and continue does, and binds an edit to a new preview", async () => {
  const seen: Array<Record<string, unknown>> = [];
  const call = async (input: Record<string, unknown>): Promise<SetupResult> => {
    seen.push(input);
    if (input.action === "inspect") return { ok: true, message: "No loop yet", continuationCandidates: candidates };
    if (input.action === "preview") {
      const asked = input.repositories as string[] | undefined;
      const repositories = (asked ?? ["/projects/old-example"]).map(path => ({ path, inProject: path.startsWith("/projects/new-example"), from: asked ? "flag" as const : "predecessor" as const }));
      return { ok: true, message: "Preview only. Nothing changes until you create it.", ticket: `t${seen.length}`, plan: { ...plan, succeeds: { configPath: PRED, loop: "example-coordinator", displayName: "Example Coordinator", held: true, thread: "thr_retired_example" }, repositories } };
    }
    if (input.action === "create") return { ok: true, message: "Background supervision started. Example Coordinator is left as it is and is archived after this loop's first completed check.", record: { id: "rec", loop: plan.loop, configPath: plan.configPath, threadId: "thr_example", project: plan.project, provider: "codex", environmentId: "env", projectId: "proj", hostId: "host" }, canStart: false, started: true, continued: { loop: "example-coordinator", started: true } };
    return { ok: true, message: "No loop yet" };
  };
  const ui = render(<SetupPanel threadId="thr_example" call={call as never} onChanged={() => {}} />);
  try {
    await ui.findByText("No loop yet");
    fireEvent.click(ui.getByRole("tab", { name: /Continue existing/ }));
    fireEvent.change(ui.getByLabelText("Loop to continue"), { target: { value: PRED } });
    fireEvent.click(ui.getByRole("button", { name: "Preview setup" }));
    const repos = await ui.findByLabelText("Repositories this loop tracks") as HTMLTextAreaElement;
    assert.equal(repos.value, "/projects/old-example");
    assert.ok(ui.getByText(/\/projects\/old-example: tracked by the loop you continue\. Not inside this thread's checkout: it is still tracked; remove it here if the work no longer happens there\./));
    assert.ok(ui.getByText("Create setup saves this setup and starts this loop. Example Coordinator holds itself and is left as it is; it is archived after this loop's first completed check."));
    assert.equal(seen.find(c => c.action === "preview")!.repositories, undefined, "the first preview lets init carry the earlier loop's list");

    fireEvent.change(repos, { target: { value: "/projects/new-example\n/projects/old-example" } });
    const create = ui.getByRole("button", { name: "Create setup" }) as HTMLButtonElement;
    assert.equal(create.disabled, true, "an edited list must be previewed first");
    assert.ok(ui.getByText("You changed the repositories: preview again to use them."));
    fireEvent.click(ui.getByRole("button", { name: "Preview again" }));
    await ui.findByText(/\/projects\/new-example: as you chose\./);
    assert.deepEqual(seen.filter(c => c.action === "preview").at(-1)!.repositories, ["/projects/new-example", "/projects/old-example"]);
    fireEvent.click(ui.getByRole("button", { name: "Create setup" }));
    await ui.findByText(/Example Coordinator is left as it is/);
    const sent = seen.find(c => c.action === "create")!;
    assert.deepEqual(sent.repositories, ["/projects/new-example", "/projects/old-example"], "create sends exactly the previewed list");
    assert.equal(sent.succeeds, PRED);
    assert.equal(seen.filter(c => c.action === "start").length, 0, "no separate Start click: the create did it");
  } finally { cleanup(); }
});
